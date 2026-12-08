package service

import (
	"context"

	"payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/bytedance/sonic"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

type ReconciliationService struct {
	repo     *postgres.PaymentRepository
	registry *vendor.Registry
	log      zerolog.Logger
}

func NewReconciliationService(repo *postgres.PaymentRepository, registry *vendor.Registry, log zerolog.Logger) *ReconciliationService {
	return &ReconciliationService{repo: repo, registry: registry, log: log}
}

func (s *ReconciliationService) ReconcileBatch(ctx context.Context) {
	items, err := s.repo.ListStalePending(ctx, 100)
	if err != nil {
		s.log.Error().Err(err).Msg("failed to list stale pending transactions")
		return
	}
	for _, tx := range items {
		entry, err := s.registry.Get(tx.VendorCode)
		if err != nil {
			continue
		}
		status, err := entry.Vendor.GetPaymentStatus(ctx, tx.VendorRefID)
		if err != nil || status == tx.Status {
			continue
		}
		if !tx.Status.CanTransitionTo(status) {
			continue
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
		if err := s.repo.UpdateStatusByVendorRefWithOutbox(ctx, tx.VendorCode, tx.VendorRefID, status, outbox); err != nil {
			s.log.Error().Err(err).Str("tx_id", tx.ID.String()).Msg("reconciliation update failed")
		}
	}
}
