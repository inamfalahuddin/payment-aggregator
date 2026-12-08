package service

import (
	"context"
	"strings"

	"payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/bytedance/sonic"
	"github.com/google/uuid"
)

type WebhookService struct {
	repo     *postgres.PaymentRepository
	registry *vendor.Registry
}

func NewWebhookService(repo *postgres.PaymentRepository, registry *vendor.Registry) *WebhookService {
	return &WebhookService{repo: repo, registry: registry}
}

func (s *WebhookService) HandleVendorWebhook(ctx context.Context, vendorParam string, headers map[string]string, rawBody []byte) error {
	vendorCode := strings.ToUpper(vendorParam)
	entry, err := s.registry.Get(vendorCode)
	if err != nil {
		return err
	}
	if err := entry.Vendor.VerifyWebhook(headers, rawBody); err != nil {
		return err
	}
	event, err := entry.Vendor.ParseWebhook(rawBody)
	if err != nil {
		return err
	}

	outboxID, err := uuid.NewV7()
	if err != nil {
		return err
	}
	payload, _ := sonic.Marshal(event)
	outbox := &domain.OutboxEvent{
		ID:            outboxID,
		AggregateType: "PAYMENT",
		AggregateID:   outboxID,
		EventType:     "WEBHOOK_DISPATCH",
		Payload:       payload,
	}

	return s.repo.UpdateStatusByVendorRefWithOutbox(ctx, vendorCode, event.VendorRefID, event.Status, outbox)
}
