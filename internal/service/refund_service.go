package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	vendor "payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/resilience"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

// RefundService sends refunds. PaymentService uses it for requests, and the worker uses it
// to finish refunds whose outcome is unknown.
type RefundService struct {
	repo     *postgres.PaymentRepository
	registry *vendor.Registry
	log      zerolog.Logger
}

func NewRefundService(repo *postgres.PaymentRepository, registry *vendor.Registry, log zerolog.Logger) *RefundService {
	return &RefundService{repo: repo, registry: registry, log: log}
}

func (s *RefundService) refund(ctx context.Context, vendorCode string, txID uuid.UUID, amount int64, reason string) (*domain.Transaction, error) {
	entry, err := s.registry.Get(vendorCode)
	if err != nil {
		return nil, err
	}
	refund, tx, err := s.repo.BeginRefund(ctx, txID, amount, reason, refundRetrySafe(entry.Vendor))
	if err != nil {
		return nil, err
	}
	callErr := entry.Vendor.RefundPayment(ctx, domain.VendorRefundRequest{
		VendorPaymentRef: tx.VendorRef(),
		RefundNo:         refund.ID.String(),
		Amount:           amount,
		Reason:           refund.Reason,
		Resumed:          refund.Resumed,
		AlreadyRefunded:  tx.RefundedAmount,
	})

	// The vendor has answered. Its answer must be stored even if the caller has gone.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if callErr != nil {
		unknown := refundOutcomeUnknown(callErr)
		if err := s.repo.CloseRefund(ctx, refund.ID, unknown, callErr); err != nil {
			return nil, errors.Join(callErr, err)
		}
		if unknown {
			return nil, fmt.Errorf("%w: %v", domain.ErrRefundOutcomeUnknown, callErr)
		}
		return nil, callErr
	}
	if err := s.repo.CompleteRefund(ctx, refund); err != nil {
		return nil, err
	}
	tx.Status = tx.StatusAfterRefund(amount)
	tx.RefundedAmount += amount
	return tx, nil
}

// ResumeUnknown tries undecided refunds again, with the same refund number. Vendors that
// cannot recognise a repeated number are left for an operator.
func (s *RefundService) ResumeUnknown(ctx context.Context) {
	var codes []string
	for _, code := range s.registry.Codes() {
		if entry, err := s.registry.Get(code); err == nil && refundRetrySafe(entry.Vendor) {
			codes = append(codes, code)
		}
	}
	refunds, err := s.repo.ListUnresolvedRefunds(ctx, codes, 100)
	if err != nil {
		s.log.Error().Err(err).Msg("failed to list unresolved refunds")
		return
	}
	for _, r := range refunds {
		log := s.log.With().Str("refund_id", r.ID.String()).Str("tx_id", r.TransactionID.String()).Logger()
		if _, err := s.refund(ctx, r.VendorCode, r.TransactionID, r.Amount, r.Reason); err != nil {
			log.Warn().Err(err).Msg("refund still not settled")
			continue
		}
		log.Info().Msg("refund settled after an unknown outcome")
	}
}

func refundRetrySafe(v domain.PaymentVendor) bool {
	r, ok := v.(domain.RefundRetrier)
	return ok && r.RefundRetrySafe()
}

// refundOutcomeUnknown reports whether the vendor may have paid despite the error. A 429
// was refused before it was processed.
func refundOutcomeUnknown(err error) bool {
	var te *resilience.TransientError
	if errors.As(err, &te) {
		return te.StatusCode != 429
	}
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}
