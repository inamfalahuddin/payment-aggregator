package postgres

import (
	"context"
	"errors"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const sendingIndex = "uq_merchant_callback_sending"

type MerchantCallbackRepository struct {
	pool *pgxpool.Pool
}

func NewMerchantCallbackRepository(pool *pgxpool.Pool) *MerchantCallbackRepository {
	return &MerchantCallbackRepository{pool: pool}
}

// GetInboundTarget loads a payment and the merchant's signing secret.
func (r *MerchantCallbackRepository) GetInboundTarget(ctx context.Context, id uuid.UUID) (*domain.CallbackTarget, error) {
	const q = `
		SELECT i.id, i.merchant_id, i.order_id, i.payment_channel, COALESCE(i.payment_method, ''),
		       i.amount, i.fee_amount, i.refunded_amount, i.currency, i.status, i.paid_at,
		       COALESCE(i.callback_url, ''), i.created_at, a.webhook_secret_enc
		FROM transaction.inbound i
		LEFT JOIN merchants.accounts a ON a.id = i.merchant_id
		WHERE i.id = $1
		LIMIT 1`
	var t domain.CallbackTarget
	var txID uuid.UUID
	err := r.pool.QueryRow(ctx, q, id).Scan(
		&txID, &t.MerchantID, &t.OrderID, &t.Channel, &t.PaymentMethod,
		&t.Amount, &t.FeeAmount, &t.RefundedAmount, &t.Currency, &t.Status, &t.PaidAt,
		&t.CallbackURL, &t.CreatedAt, &t.SecretEnc,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Direction = domain.CallbackInbound
	t.TransactionID = txID.String()
	return &t, nil
}

// GetOutboundTarget loads a settlement or disbursement and the merchant's signing secret.
func (r *MerchantCallbackRepository) GetOutboundTarget(ctx context.Context, id uuid.UUID) (*domain.CallbackTarget, error) {
	const q = `
		SELECT o.id, o.merchant_id, o.type, o.period_date, o.gross_amount, o.fee_amount, o.net_amount,
		       o.currency, COALESCE(o.destination_bank_code, ''), o.status,
		       COALESCE(o.callback_url, ''), a.webhook_secret_enc
		FROM transaction.outbound o
		LEFT JOIN merchants.accounts a ON a.id = o.merchant_id
		WHERE o.id = $1`
	var t domain.CallbackTarget
	var txID uuid.UUID
	err := r.pool.QueryRow(ctx, q, id).Scan(
		&txID, &t.MerchantID, &t.Type, &t.PeriodDate, &t.GrossAmount, &t.FeeAmount, &t.NetAmount,
		&t.Currency, &t.DestinationBankCode, &t.Status,
		&t.CallbackURL, &t.SecretEnc,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Direction = domain.CallbackOutbound
	t.TransactionID = txID.String()
	return &t, nil
}

// StartManual records a manual Notify as a job already in SENDING. The partial unique index
// allows only one SENDING job per transaction, so a second press gets ErrNotifyInProgress.
func (r *MerchantCallbackRepository) StartManual(ctx context.Context, t *domain.CallbackTarget, actor string, lease time.Duration) (*domain.MerchantCallback, error) {
	txID, err := uuid.Parse(t.TransactionID)
	if err != nil {
		return nil, err
	}
	var createdAt any
	if t.Direction == domain.CallbackInbound {
		createdAt = t.CreatedAt
	}
	const q = `
		INSERT INTO transaction.merchant_callbacks (
			direction, transaction_id, transaction_created_at, merchant_id,
			event_key, status_at_event, callback_url, trigger, actor, state,
			attempt_count, max_attempts, next_attempt_at, locked_until
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 'MANUAL', $8, 'SENDING', 0, 1, NOW(), NOW() + make_interval(secs => $9))
		RETURNING id, created_at`
	cb := &domain.MerchantCallback{
		Direction:     t.Direction,
		TransactionID: t.TransactionID,
		MerchantID:    t.MerchantID,
		EventKey:      "MANUAL:" + uuid.NewString(),
		StatusAtEvent: t.Status,
		CallbackURL:   t.CallbackURL,
		Trigger:       domain.CallbackTriggerManual,
		Actor:         actor,
		State:         domain.CallbackSending,
		MaxAttempts:   1,
	}
	var id uuid.UUID
	err = r.pool.QueryRow(ctx, q,
		string(t.Direction), txID, createdAt, t.MerchantID,
		cb.EventKey, cb.StatusAtEvent, cb.CallbackURL, actor, lease.Seconds(),
	).Scan(&id, &cb.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == sendingIndex {
			return nil, domain.ErrNotifyInProgress
		}
		return nil, err
	}
	cb.ID = id.String()
	return cb, nil
}

// SupersedePending marks automatic jobs for the same status as superseded once a manual
// notify succeeded (FR-019), so the merchant is not sent the same status again by the worker.
func (r *MerchantCallbackRepository) SupersedePending(ctx context.Context, direction domain.CallbackDirection, transactionID string, statusAtEvent string) error {
	txID, err := uuid.Parse(transactionID)
	if err != nil {
		return err
	}
	const q = `
		UPDATE transaction.merchant_callbacks
		SET state = 'SUPERSEDED', updated_at = NOW()
		WHERE direction = $1 AND transaction_id = $2 AND status_at_event = $3
		  AND trigger = 'AUTO' AND state = 'PENDING'`
	_, err = r.pool.Exec(ctx, q, string(direction), txID, statusAtEvent)
	return err
}

// ClaimDue locks up to limit due automatic jobs for sending. At most one job per transaction
// is claimed, and a transaction with a send already in flight is skipped.
func (r *MerchantCallbackRepository) ClaimDue(ctx context.Context, limit int, lease time.Duration) ([]domain.MerchantCallback, error) {
	const q = `
		WITH candidates AS (
			SELECT DISTINCT ON (m.direction, m.transaction_id) m.id, m.next_attempt_at
			FROM transaction.merchant_callbacks m
			WHERE m.state = 'PENDING' AND m.next_attempt_at <= NOW()
			  AND NOT EXISTS (
				SELECT 1 FROM transaction.merchant_callbacks s
				WHERE s.direction = m.direction AND s.transaction_id = m.transaction_id AND s.state = 'SENDING')
			ORDER BY m.direction, m.transaction_id, m.next_attempt_at
		),
		due AS (
			SELECT id FROM candidates ORDER BY next_attempt_at LIMIT $1
		)
		UPDATE transaction.merchant_callbacks m
		SET state = 'SENDING', locked_until = NOW() + make_interval(secs => $2), updated_at = NOW()
		WHERE m.id IN (SELECT id FROM due) AND m.state = 'PENDING'
		RETURNING m.id, m.direction, m.transaction_id, m.merchant_id, m.event_key, m.status_at_event,
		          m.callback_url, m.trigger, COALESCE(m.actor, ''), m.state, m.attempt_count, m.max_attempts,
		          m.next_attempt_at, m.locked_until, m.created_at, m.updated_at`
	rows, err := r.pool.Query(ctx, q, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.MerchantCallback
	for rows.Next() {
		cb, err := scanCallback(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, cb)
	}
	return out, rows.Err()
}

// SweepExpiredLeases returns jobs whose process died during SENDING. Automatic jobs go back to
// PENDING (or FAILED when no attempts are left). Manual jobs become FAILED. Returns the count.
func (r *MerchantCallbackRepository) SweepExpiredLeases(ctx context.Context) (int64, error) {
	const q = `
		UPDATE transaction.merchant_callbacks
		SET state = CASE
				WHEN trigger = 'MANUAL' THEN 'FAILED'
				WHEN attempt_count >= max_attempts THEN 'FAILED'
				ELSE 'PENDING' END,
		    last_error = 'LEASE_EXPIRED',
		    locked_until = NULL,
		    next_attempt_at = NOW(),
		    updated_at = NOW()
		WHERE state = 'SENDING' AND locked_until < NOW()`
	tag, err := r.pool.Exec(ctx, q)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// RecordAttempt stores one HTTP try for a notification.
func (r *MerchantCallbackRepository) RecordAttempt(ctx context.Context, a domain.CallbackAttempt) error {
	callbackID, err := uuid.Parse(a.CallbackID)
	if err != nil {
		return err
	}
	const q = `
		INSERT INTO transaction.merchant_callback_attempts
			(callback_id, attempt_no, url, request_body, http_status, response_body, error, duration_ms)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), $8)`
	_, err = r.pool.Exec(ctx, q, callbackID, a.AttemptNo, a.URL, a.RequestBody,
		a.HTTPStatus, a.ResponseBody, a.Error, a.DurationMs)
	return err
}

// FinishAttempt updates a job after one try. The attempt count is raised by one. The caller
// decides the state (SENT, PENDING for a retry, or FAILED) and the next attempt time.
func (r *MerchantCallbackRepository) FinishAttempt(ctx context.Context, callbackID string, state domain.CallbackState, httpStatus *int, errText string, nextAttemptAt time.Time) error {
	id, err := uuid.Parse(callbackID)
	if err != nil {
		return err
	}
	const q = `
		UPDATE transaction.merchant_callbacks
		SET state = $2,
		    attempt_count = attempt_count + 1,
		    last_http_status = $3,
		    last_error = NULLIF($4, ''),
		    next_attempt_at = $5,
		    locked_until = NULL,
		    updated_at = NOW()
		WHERE id = $1`
	_, err = r.pool.Exec(ctx, q, id, string(state), httpStatus, errText, nextAttemptAt)
	return err
}

// History returns every notification for one transaction, newest first, each with its attempts.
func (r *MerchantCallbackRepository) History(ctx context.Context, direction domain.CallbackDirection, transactionID string) ([]domain.MerchantCallback, map[string][]domain.CallbackAttempt, error) {
	txID, err := uuid.Parse(transactionID)
	if err != nil {
		return nil, nil, err
	}
	const q = `
		SELECT id, direction, transaction_id, merchant_id, event_key, status_at_event,
		       callback_url, trigger, COALESCE(actor, ''), state, attempt_count, max_attempts,
		       next_attempt_at, locked_until, created_at, updated_at
		FROM transaction.merchant_callbacks
		WHERE direction = $1 AND transaction_id = $2
		ORDER BY created_at DESC, id DESC`
	rows, err := r.pool.Query(ctx, q, string(direction), txID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var items []domain.MerchantCallback
	for rows.Next() {
		cb, err := scanCallback(rows)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, cb)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	attempts := make(map[string][]domain.CallbackAttempt, len(items))
	if len(items) == 0 {
		return items, attempts, nil
	}
	const aq = `
		SELECT id, callback_id, attempt_no, url, request_body, http_status,
		       COALESCE(response_body, ''), COALESCE(error, ''), COALESCE(duration_ms, 0), created_at
		FROM transaction.merchant_callback_attempts
		WHERE callback_id IN (
			SELECT id FROM transaction.merchant_callbacks WHERE direction = $1 AND transaction_id = $2)
		ORDER BY callback_id, attempt_no`
	arows, err := r.pool.Query(ctx, aq, string(direction), txID)
	if err != nil {
		return nil, nil, err
	}
	defer arows.Close()
	for arows.Next() {
		var a domain.CallbackAttempt
		var cbID uuid.UUID
		if err := arows.Scan(&a.ID, &cbID, &a.AttemptNo, &a.URL, &a.RequestBody, &a.HTTPStatus,
			&a.ResponseBody, &a.Error, &a.DurationMs, &a.CreatedAt); err != nil {
			return nil, nil, err
		}
		a.CallbackID = cbID.String()
		attempts[a.CallbackID] = append(attempts[a.CallbackID], a)
	}
	return items, attempts, arows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanCallback(row rowScanner) (domain.MerchantCallback, error) {
	var cb domain.MerchantCallback
	var id, txID uuid.UUID
	var direction, trig, state string
	err := row.Scan(
		&id, &direction, &txID, &cb.MerchantID, &cb.EventKey, &cb.StatusAtEvent,
		&cb.CallbackURL, &trig, &cb.Actor, &state, &cb.AttemptCount, &cb.MaxAttempts,
		&cb.NextAttemptAt, &cb.LockedUntil, &cb.CreatedAt, &cb.UpdatedAt,
	)
	if err != nil {
		return cb, err
	}
	cb.ID = id.String()
	cb.TransactionID = txID.String()
	cb.Direction = domain.CallbackDirection(direction)
	cb.Trigger = domain.CallbackTrigger(trig)
	cb.State = domain.CallbackState(state)
	return cb, nil
}
