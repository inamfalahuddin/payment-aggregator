package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/channel"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/resilience"
	"payment-aggregator/internal/security"

	"github.com/bytedance/sonic"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

type CreatePaymentInput struct {
	MerchantID      string
	OrderID         string
	IdempotencyKey  string
	Amount          int64
	Currency        string
	Channel         string
	PreferredVendor string
	CustomerName    string
	CustomerEmail   string
	// CallbackURL is optional. Empty means the merchant's default webhook_url is used.
	CallbackURL string
}

type PaymentService struct {
	repo     *postgres.PaymentRepository
	registry *vendor.Registry
	channels *channel.Router
	refunds  *RefundService
	// allowHTTPCallback permits http:// callback URLs. Only true in development.
	allowHTTPCallback bool
}

func NewPaymentService(repo *postgres.PaymentRepository, registry *vendor.Registry, channels *channel.Router) *PaymentService {
	return &PaymentService{repo: repo, registry: registry, channels: channels, refunds: NewRefundService(repo, registry, zerolog.Nop())}
}

// WithAllowHTTPCallback sets whether http:// callback URLs are accepted (development only).
func (s *PaymentService) WithAllowHTTPCallback(allow bool) *PaymentService {
	s.allowHTTPCallback = allow
	return s
}

func (s *PaymentService) CreatePayment(ctx context.Context, in CreatePaymentInput) (*domain.Transaction, error) {
	if in.OrderID == "" || in.Amount <= 0 || in.Channel == "" {
		return nil, fmt.Errorf("%w: order_id, amount > 0, and channel are required", domain.ErrValidation)
	}
	if in.Currency == "" {
		in.Currency = "IDR"
	}
	// What the database cannot store is refused before the vendor creates a payment for it.
	if err := errors.Join(
		checkText("order_id", in.OrderID, 64),
		checkText("channel", in.Channel, 32),
		checkText("currency", in.Currency, 3),
	); err != nil {
		return nil, err
	}
	// Checked before any vendor is called, so an invalid address never reaches a vendor.
	if in.CallbackURL != "" {
		if err := security.ValidateCallbackURL(in.CallbackURL, s.allowHTTPCallback); err != nil {
			return nil, fmt.Errorf("%w: %v", domain.ErrValidation, err)
		}
	}

	txID, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}

	// The channel router tries the channel's vendors by priority and switches
	// to the next one when a vendor is unhealthy.
	outcome, err := s.channels.Dispatch(ctx, domain.VendorCreateRequest{
		TransactionID:  txID.String(),
		OrderID:        in.OrderID,
		IdempotencyKey: in.IdempotencyKey,
		Amount:         in.Amount,
		Currency:       in.Currency,
		Channel:        in.Channel,
		CustomerName:   in.CustomerName,
		CustomerEmail:  in.CustomerEmail,
	}, in.PreferredVendor)
	dispatchErr := err
	vendorCode := outcome.Vendor
	vResp := outcome.Response

	now := time.Now().UTC()
	status := domain.StatusPending
	if err != nil {
		switch {
		case vendorCode == "":
			// No vendor was called, so there is no gateway transaction to record.
			return nil, err
		case errors.Is(err, context.DeadlineExceeded) || resilience.IsTransient(err):
			// Timeout ambiguity: record as PENDING_AMBIGUOUS for reconciliation worker
			status = domain.StatusPendingAmbiguous
		default:
			// The vendor rejected the payment. The record is kept as FAILED, and
			// the vendor's error is still returned to the merchant.
			status = domain.StatusFailed
		}
	} else if vResp.Status != "" {
		status = vResp.Status
	}

	var expiresAt *time.Time
	if vResp.ExpiresAt > 0 {
		t := time.Unix(vResp.ExpiresAt, 0).UTC()
		expiresAt = &t
	}

	txData := &domain.Transaction{
		ID:             txID,
		MerchantID:     in.MerchantID,
		OrderID:        in.OrderID,
		IdempotencyKey: in.IdempotencyKey,
		VendorCode:     vendorCode,
		VendorRefID:    vResp.VendorRefID,
		VendorReferenceNo: vResp.ReferenceNo,
		Channel:        in.Channel,
		Amount:         in.Amount,
		FeeAmount:      calculateFee(in.Channel, in.Amount),
		Currency:       in.Currency,
		Status:         status,
		PaymentCode:    vResp.PaymentCode,
		PaymentMethod:  vResp.PaymentMethod,
		PaymentURL:     vResp.PaymentURL,
		CallbackURL:    in.CallbackURL,
		ExpiresAt:      expiresAt,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	if status == domain.StatusFailed {
		// No PAYMENT_CREATED event for a rejected payment. The merchant gets the
		// error in this response.
		if err := s.repo.CreateTransactionWithOutbox(ctx, txData, nil); err != nil {
			return nil, errors.Join(dispatchErr, fmt.Errorf("store failed transaction: %w", err))
		}
		return nil, dispatchErr
	}

	outboxID, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	payload, _ := sonic.Marshal(txData)
	outbox := &domain.OutboxEvent{
		ID:            outboxID,
		AggregateType: "PAYMENT",
		AggregateID:   txID,
		EventType:     "PAYMENT_CREATED",
		Payload:       payload,
	}

	if err := s.repo.CreateTransactionWithOutbox(ctx, txData, outbox); err != nil {
		return nil, err
	}
	return txData, nil
}

func (s *PaymentService) GetPayment(ctx context.Context, merchantID string, id uuid.UUID) (*domain.Transaction, error) {
	return s.repo.GetByIDForMerchant(ctx, id, merchantID)
}

// SyncPayment menanyakan status terbaru ke vendor untuk satu pembayaran yang belum
// final, lalu mengembalikan data terbaru. Dipakai saat merchant tidak mau menunggu
// siklus reconcile (30 detik) atau callback vendor belum sampai.
func (s *PaymentService) SyncPayment(ctx context.Context, merchantID string, id uuid.UUID) (*domain.Transaction, error) {
	tx, err := s.repo.GetByIDForMerchant(ctx, id, merchantID)
	if err != nil {
		return nil, err
	}
	if tx.Status != domain.StatusPending && tx.Status != domain.StatusPendingAmbiguous {
		return tx, nil
	}
	entry, err := s.registry.Get(tx.VendorCode)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", domain.ErrVendorUnavailable, err.Error())
	}
	status, err := entry.Vendor.GetPaymentStatus(ctx, tx.VendorRef())
	if err != nil {
		return nil, fmt.Errorf("%w: status lookup: %s", domain.ErrVendorUnavailable, err.Error())
	}
	if tx.Status == domain.StatusPendingAmbiguous && (status == domain.StatusExpired || status == domain.StatusCancelled) {
		status = domain.StatusFailed
	}
	applyVendorStatus(ctx, s.repo, zerolog.Nop(), *tx, status)
	return s.repo.GetByIDForMerchant(ctx, id, merchantID)
}

func (s *PaymentService) ListPayments(ctx context.Context, merchantID, status, cursor string, limit int) ([]domain.Transaction, string, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var cursorTime *time.Time
	var cursorID *uuid.UUID
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return nil, "", fmt.Errorf("%w: invalid cursor", domain.ErrValidation)
		}
		parts := strings.SplitN(string(raw), "|", 2)
		if len(parts) != 2 {
			return nil, "", fmt.Errorf("%w: invalid cursor format", domain.ErrValidation)
		}
		nanos, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			return nil, "", fmt.Errorf("%w: invalid cursor timestamp", domain.ErrValidation)
		}
		id, err := uuid.Parse(parts[1])
		if err != nil {
			return nil, "", fmt.Errorf("%w: invalid cursor id", domain.ErrValidation)
		}
		t := time.Unix(0, nanos).UTC()
		cursorTime = &t
		cursorID = &id
	}

	items, err := s.repo.ListByMerchantKeyset(ctx, merchantID, status, cursorTime, cursorID, limit)
	if err != nil {
		return nil, "", err
	}

	var nextCursor string
	if len(items) == limit {
		last := items[len(items)-1]
		raw := strconv.FormatInt(last.CreatedAt.UnixNano(), 10) + "|" + last.ID.String()
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(raw))
	}
	return items, nextCursor, nil
}

// CancelPayment is the merchant path: the transaction must belong to merchantID.
func (s *PaymentService) CancelPayment(ctx context.Context, merchantID string, id uuid.UUID) (*domain.Transaction, error) {
	txData, err := s.repo.GetByIDForMerchant(ctx, id, merchantID)
	if err != nil {
		return nil, err
	}
	return s.cancel(ctx, txData)
}

// AdminCancelPayment is the operator path: the transaction is found for any merchant.
func (s *PaymentService) AdminCancelPayment(ctx context.Context, id uuid.UUID) (*domain.Transaction, error) {
	txData, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.cancel(ctx, txData)
}

// RefundPayment is the merchant path: the transaction must belong to merchantID.
func (s *PaymentService) RefundPayment(ctx context.Context, merchantID string, id uuid.UUID, amount int64, reason string) (*domain.Transaction, error) {
	if err := checkText("reason", reason, 0); err != nil {
		return nil, err
	}
	txData, err := s.repo.GetByIDForMerchant(ctx, id, merchantID)
	if err != nil {
		return nil, err
	}
	return s.refunds.refund(ctx, txData.VendorCode, txData.ID, amount, reason)
}

// AdminRefundPayment is the operator path: the transaction is found for any merchant.
func (s *PaymentService) AdminRefundPayment(ctx context.Context, id uuid.UUID, amount int64, reason string) (*domain.Transaction, error) {
	if err := checkText("reason", reason, 0); err != nil {
		return nil, err
	}
	txData, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.refunds.refund(ctx, txData.VendorCode, txData.ID, amount, reason)
}

// cancel expires the vendor's QR, then records CANCELLED. Both merchant and operator paths end here.
func (s *PaymentService) cancel(ctx context.Context, txData *domain.Transaction) (*domain.Transaction, error) {
	if !txData.Status.CanTransitionTo(domain.StatusCancelled) {
		return nil, domain.ErrInvalidStateTransition
	}
	entry, err := s.registry.Get(txData.VendorCode)
	if err != nil {
		return nil, err
	}
	if err := entry.Vendor.CancelPayment(ctx, txData.VendorRef()); err != nil {
		if resilience.IsTransient(err) {
			return nil, fmt.Errorf("%w: %v", domain.ErrVendorUnavailable, err)
		}
		return nil, err
	}
	if err := s.repo.UpdateStatus(ctx, txData.ID, txData.MerchantID, domain.StatusCancelled); err != nil {
		return nil, err
	}
	txData.Status = domain.StatusCancelled
	return txData, nil
}

// checkText refuses text that does not fit its database column (max characters, 0 for no
// limit) or that PostgreSQL cannot store at all.
func checkText(field, value string, max int) error {
	if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return fmt.Errorf("%w: %s contains invalid characters", domain.ErrValidation, field)
	}
	if max > 0 && utf8.RuneCountInString(value) > max {
		return fmt.Errorf("%w: %s must be at most %d characters", domain.ErrValidation, field, max)
	}
	return nil
}

func calculateFee(channel string, amount int64) int64 {
	if strings.HasPrefix(channel, "VA_") {
		return 4000
	}
	return (amount * 7) / 1000 // 0.7% MDR for QRIS/E-Wallet
}
