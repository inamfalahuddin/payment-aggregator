package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/bytedance/sonic"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

const (
	reconcileBatchSize   = 100
	reconcileConcurrency = 10
	// reconcileBudget ends a run before the worker's next tick (reconcileInterval).
	reconcileBudget = 4 * time.Second
	// ReconcileInterval is how often the worker asks the vendors about undecided payments.
	// DOKU QRIS sends no webhook to us yet, so this polling is what moves a paid QR to SUCCESS.
	ReconcileInterval = 5 * time.Second
	// ambiguousMaxAge is longer than any QR we create stays valid (24h).
	ambiguousMaxAge = 25 * time.Hour
)

type ReconciliationService struct {
	repo     *postgres.PaymentRepository
	registry *vendor.Registry
	log      zerolog.Logger

	// Where the last batch ended. Only the worker loop calls Reconcile.
	after   time.Time
	afterID uuid.UUID
}

func NewReconciliationService(repo *postgres.PaymentRepository, registry *vendor.Registry, log zerolog.Logger) *ReconciliationService {
	return &ReconciliationService{repo: repo, registry: registry, log: log}
}

// Reconcile asks the vendors about every undecided payment. A run that takes too long
// stops, and the next one continues from there, so no payment is left out.
func (s *ReconciliationService) Reconcile(ctx context.Context) {
	for deadline := time.Now().Add(reconcileBudget); ctx.Err() == nil && time.Now().Before(deadline); {
		if !s.reconcileBatch(ctx) {
			return
		}
	}
}

// reconcileBatch checks the next batch and reports whether more are waiting.
func (s *ReconciliationService) reconcileBatch(ctx context.Context) bool {
	items, err := s.repo.ListStalePending(ctx, s.after, s.afterID, reconcileBatchSize)
	if err != nil {
		s.log.Error().Err(err).Msg("failed to list stale pending transactions")
		return false
	}
	more := len(items) == reconcileBatchSize
	if more {
		last := items[len(items)-1]
		s.after, s.afterID = last.CreatedAt, last.ID
	} else {
		s.after, s.afterID = time.Time{}, uuid.Nil
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, reconcileConcurrency)
	for _, tx := range items {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			s.reconcileOne(ctx, tx)
		}()
	}
	wg.Wait()
	return more
}

func (s *ReconciliationService) reconcileOne(ctx context.Context, tx domain.Transaction) {
	entry, err := s.registry.Get(tx.VendorCode)
	if err != nil {
		return
	}
	status, err := entry.Vendor.GetPaymentStatus(ctx, tx.VendorRef())
	if err != nil {
		if !neverPayable(tx, err, time.Now()) {
			s.log.Warn().Err(err).Str("tx_id", tx.ID.String()).Msg("payment status lookup failed")
			return
		}
		status = domain.StatusFailed
	}
	if tx.Status == domain.StatusPendingAmbiguous && (status == domain.StatusExpired || status == domain.StatusCancelled) {
		status = domain.StatusFailed // the merchant was never given this payment
	}
	applyVendorStatus(ctx, s.repo, s.log, tx, status)
}

// applyVendorStatus moves tx to the status the vendor reported, when the state machine
// allows it, and queues the merchant webhook in the same transaction. Shared by the
// reconciliation worker and the on-demand sync endpoint.
func applyVendorStatus(ctx context.Context, repo *postgres.PaymentRepository, log zerolog.Logger, tx domain.Transaction, status domain.TransactionStatus) {
	if status == tx.Status || !tx.Status.CanTransitionTo(status) {
		return
	}

	outboxID, _ := uuid.NewV7()
	payload, _ := sonic.Marshal(map[string]any{
		"transaction_id": tx.ID.String(),
		"merchant_id":    tx.MerchantID,
		"status":         status,
	})
	outbox := &domain.OutboxEvent{
		ID:            outboxID,
		AggregateType: "PAYMENT",
		AggregateID:   tx.ID,
		EventType:     "WEBHOOK_DISPATCH",
		Payload:       payload,
	}
	err := repo.UpdateStatusByVendorRefWithOutbox(ctx, tx.VendorCode, tx.VendorRefID, tx.Status, status, outbox)
	if err != nil && !errors.Is(err, domain.ErrNotFound) { // not found: it changed while the vendor was asked
		log.Error().Err(err).Str("tx_id", tx.ID.String()).Msg("reconciliation update failed")
	}
}

// neverPayable reports whether an ambiguous payment can be closed as FAILED although the
// vendor gave no status. Its create call got no answer, so the merchant never received
// anything to pay with. It is closed when the vendor does not know it, or when the vendor
// refuses the lookup and any QR it may have made has expired.
func neverPayable(tx domain.Transaction, err error, now time.Time) bool {
	if tx.Status != domain.StatusPendingAmbiguous || tx.PaymentCode != "" || tx.PaymentURL != "" {
		return false
	}
	return errors.Is(err, domain.ErrNotFound) ||
		(errors.Is(err, domain.ErrValidation) && now.Sub(tx.CreatedAt) > ambiguousMaxAge)
}
