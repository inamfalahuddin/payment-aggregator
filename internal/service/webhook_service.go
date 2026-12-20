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

// HandleVendorWebhook verifies and applies one vendor callback. It returns the parsed
// event so the caller can log it, and the zero event when the callback was rejected
// before it could be parsed.
func (s *WebhookService) HandleVendorWebhook(ctx context.Context, vendorParam string, headers map[string]string, rawBody []byte) (domain.VendorWebhookEvent, error) {
	vendorCode := strings.ToUpper(vendorParam)
	entry, err := s.registry.Get(vendorCode)
	if err != nil {
		return domain.VendorWebhookEvent{}, err
	}
	if err := entry.Vendor.VerifyWebhook(headers, rawBody); err != nil {
		return domain.VendorWebhookEvent{}, err
	}
	event, err := entry.Vendor.ParseWebhook(rawBody)
	if err != nil {
		return domain.VendorWebhookEvent{}, err
	}

	outboxID, err := uuid.NewV7()
	if err != nil {
		return event, err
	}
	payload, _ := sonic.Marshal(event)
	outbox := &domain.OutboxEvent{
		ID:            outboxID,
		AggregateType: "PAYMENT",
		AggregateID:   outboxID,
		EventType:     "WEBHOOK_DISPATCH",
		Payload:       payload,
	}

	return event, s.repo.UpdateStatusByVendorRefWithOutbox(ctx, vendorCode, event.VendorRefID, "", event.Status, outbox)
}
