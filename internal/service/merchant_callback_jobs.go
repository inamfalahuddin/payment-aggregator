package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

// nonRetryableCallbackErrors are failures a retry cannot fix. The job goes straight to FAILED.
var nonRetryableCallbackErrors = map[string]bool{
	"NO_SIGNING_SECRET": true,
	"NO_CALLBACK_URL":   true,
	"BUILD_FAILED":      true,
	"INVALID_URL":       true,
}

const dispatchConcurrency = 10

// CallbackDispatcher sends automatic notifications queued by the database triggers.
// It runs in the worker on a ticker. Several worker replicas can run it at once: the
// claim uses row locks, so no job is sent twice in parallel.
type CallbackDispatcher struct {
	repo   *postgres.MerchantCallbackRepository
	sender *CallbackSender
	batch  int
	lease  time.Duration
	log    zerolog.Logger
	now    func() time.Time
}

func NewCallbackDispatcher(repo *postgres.MerchantCallbackRepository, sender *CallbackSender, batch int, lease time.Duration, log zerolog.Logger) *CallbackDispatcher {
	return &CallbackDispatcher{repo: repo, sender: sender, batch: batch, lease: lease, log: log, now: time.Now}
}

// DispatchBatch sweeps expired leases, claims due jobs and sends them. It returns how many
// jobs it processed. Errors on single jobs are logged and do not stop the batch.
func (d *CallbackDispatcher) DispatchBatch(ctx context.Context) (int, error) {
	if swept, err := d.repo.SweepExpiredLeases(ctx); err != nil {
		return 0, err
	} else if swept > 0 {
		d.log.Warn().Int64("swept", swept).Msg("callback leases expired, jobs requeued or failed")
	}

	jobs, err := d.repo.ClaimDue(ctx, d.batch, d.lease)
	if err != nil {
		return 0, err
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, dispatchConcurrency)
	for _, job := range jobs {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if err := d.process(ctx, job); err != nil {
				d.log.Error().Err(err).Str("callback_id", job.ID).Msg("callback job could not be finished")
			}
		}()
	}
	wg.Wait()
	return len(jobs), nil
}

func (d *CallbackDispatcher) process(ctx context.Context, job domain.MerchantCallback) error {
	target, err := loadCallbackTarget(ctx, d.repo, job.Direction, job.TransactionID)
	if err != nil {
		// The transaction is gone, so no retry can succeed.
		return finishWithError(ctx, d.repo, job, d.now(), "TRANSACTION_NOT_FOUND", nil)
	}

	attempt := d.sender.Send(ctx, job, target)
	attempt.AttemptNo = job.AttemptCount + 1
	if err := d.repo.RecordAttempt(ctx, attempt); err != nil {
		return err
	}

	now := d.now()
	if attempt.Error == "" {
		d.log.Info().Str("callback_id", job.ID).Str("direction", string(job.Direction)).
			Int("attempt", attempt.AttemptNo).Msg("callback delivered")
		return d.repo.FinishAttempt(ctx, job.ID, domain.CallbackSent, attempt.HTTPStatus, "", job.NextAttemptAt)
	}

	d.log.Warn().Str("callback_id", job.ID).Str("error", attempt.Error).
		Int("attempt", attempt.AttemptNo).Msg("callback attempt failed")
	if nonRetryableCallbackErrors[attempt.Error] {
		return d.repo.FinishAttempt(ctx, job.ID, domain.CallbackFailed, attempt.HTTPStatus, attempt.Error, now)
	}
	next, retry := nextAttemptAt(attempt.AttemptNo, now)
	if !retry {
		return d.repo.FinishAttempt(ctx, job.ID, domain.CallbackFailed, attempt.HTTPStatus, attempt.Error, now)
	}
	return d.repo.FinishAttempt(ctx, job.ID, domain.CallbackPending, attempt.HTTPStatus, attempt.Error, next)
}

// finishWithError records an attempt-less failure and marks the job FAILED.
func finishWithError(ctx context.Context, repo *postgres.MerchantCallbackRepository, job domain.MerchantCallback, now time.Time, code string, status *int) error {
	return repo.FinishAttempt(ctx, job.ID, domain.CallbackFailed, status, code, now)
}

// CallbackNotifier sends one notification now, for the operator's Notify button.
type CallbackNotifier struct {
	repo   *postgres.MerchantCallbackRepository
	sender *CallbackSender
	lease  time.Duration
}

func NewCallbackNotifier(repo *postgres.MerchantCallbackRepository, sender *CallbackSender, lease time.Duration) *CallbackNotifier {
	return &CallbackNotifier{repo: repo, sender: sender, lease: lease}
}

// NotifyResult is the answer to a manual Notify (contracts/admin-api.md).
type NotifyResult struct {
	CallbackID  string               `json:"callback_id"`
	State       domain.CallbackState `json:"state"`
	HTTPStatus  *int                 `json:"http_status"`
	Error       *string              `json:"error"`
	DurationMs  int                  `json:"duration_ms"`
	CallbackURL string               `json:"callback_url"`
}

// Notify sends the transaction's current status to its callback URL. A second press while
// a send is running gets domain.ErrNotifyInProgress. On success, pending automatic jobs for
// the same status are superseded so the merchant is not sent it twice.
func (n *CallbackNotifier) Notify(ctx context.Context, direction domain.CallbackDirection, transactionID string, actor string) (NotifyResult, error) {
	target, err := loadCallbackTarget(ctx, n.repo, direction, transactionID)
	if err != nil {
		return NotifyResult{}, err
	}
	if target.CallbackURL == "" {
		return NotifyResult{}, domain.ErrNoCallbackURL
	}

	job, err := n.repo.StartManual(ctx, target, actor, n.lease)
	if err != nil {
		return NotifyResult{}, err
	}

	attempt := n.sender.Send(ctx, *job, target)
	attempt.AttemptNo = 1
	if err := n.repo.RecordAttempt(ctx, attempt); err != nil {
		return NotifyResult{}, err
	}

	res := NotifyResult{
		CallbackID:  job.ID,
		HTTPStatus:  attempt.HTTPStatus,
		DurationMs:  attempt.DurationMs,
		CallbackURL: target.CallbackURL,
		State:       domain.CallbackSent,
	}
	if attempt.Error == "" {
		if err := n.repo.FinishAttempt(ctx, job.ID, domain.CallbackSent, attempt.HTTPStatus, "", time.Now()); err != nil {
			return NotifyResult{}, err
		}
		if err := n.repo.SupersedePending(ctx, direction, transactionID, target.Status); err != nil {
			return NotifyResult{}, err
		}
		return res, nil
	}

	res.State = domain.CallbackFailed
	errText := attempt.Error
	res.Error = &errText
	if err := n.repo.FinishAttempt(ctx, job.ID, domain.CallbackFailed, attempt.HTTPStatus, attempt.Error, time.Now()); err != nil {
		return NotifyResult{}, err
	}
	return res, nil
}

// CallbackHistory is the operator view of one transaction's notifications.
type CallbackHistory struct {
	CallbackURL string                   `json:"callback_url"`
	Items       []CallbackHistoryItem    `json:"items"`
}

type CallbackHistoryItem struct {
	CallbackID    string                  `json:"callback_id"`
	Trigger       domain.CallbackTrigger  `json:"trigger"`
	Actor         string                  `json:"actor,omitempty"`
	StatusAtEvent string                  `json:"status_at_event"`
	State         domain.CallbackState    `json:"state"`
	AttemptCount  int                     `json:"attempt_count"`
	NextAttemptAt *time.Time              `json:"next_attempt_at"`
	CreatedAt     time.Time               `json:"created_at"`
	Attempts      []CallbackAttemptView   `json:"attempts"`
}

type CallbackAttemptView struct {
	AttemptNo    int       `json:"attempt_no"`
	URL          string    `json:"url"`
	HTTPStatus   *int      `json:"http_status"`
	Error        string    `json:"error,omitempty"`
	DurationMs   int       `json:"duration_ms"`
	ResponseBody string    `json:"response_body"`
	CreatedAt    time.Time `json:"created_at"`
}

// History returns every notification for a transaction, newest first, with attempts.
func (n *CallbackNotifier) History(ctx context.Context, direction domain.CallbackDirection, transactionID string) (CallbackHistory, error) {
	target, err := loadCallbackTarget(ctx, n.repo, direction, transactionID)
	if err != nil {
		return CallbackHistory{}, err
	}
	jobs, attempts, err := n.repo.History(ctx, direction, transactionID)
	if err != nil {
		return CallbackHistory{}, err
	}
	out := CallbackHistory{CallbackURL: target.CallbackURL, Items: make([]CallbackHistoryItem, 0, len(jobs))}
	for _, j := range jobs {
		item := CallbackHistoryItem{
			CallbackID:    j.ID,
			Trigger:       j.Trigger,
			Actor:         j.Actor,
			StatusAtEvent: j.StatusAtEvent,
			State:         j.State,
			AttemptCount:  j.AttemptCount,
			CreatedAt:     j.CreatedAt,
			Attempts:      []CallbackAttemptView{},
		}
		if j.State == domain.CallbackPending {
			next := j.NextAttemptAt
			item.NextAttemptAt = &next
		}
		for _, a := range attempts[j.ID] {
			item.Attempts = append(item.Attempts, CallbackAttemptView{
				AttemptNo:    a.AttemptNo,
				URL:          a.URL,
				HTTPStatus:   a.HTTPStatus,
				Error:        a.Error,
				DurationMs:   a.DurationMs,
				ResponseBody: a.ResponseBody,
				CreatedAt:    a.CreatedAt,
			})
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// loadCallbackTarget loads the transaction behind a notification. Unknown ids → ErrNotFound.
func loadCallbackTarget(ctx context.Context, repo *postgres.MerchantCallbackRepository, direction domain.CallbackDirection, transactionID string) (*domain.CallbackTarget, error) {
	id, err := uuid.Parse(transactionID)
	if err != nil {
		return nil, domain.ErrValidation
	}
	switch direction {
	case domain.CallbackInbound:
		return repo.GetInboundTarget(ctx, id)
	case domain.CallbackOutbound:
		return repo.GetOutboundTarget(ctx, id)
	default:
		return nil, errors.New("unknown callback direction")
	}
}
