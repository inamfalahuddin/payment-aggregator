package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

type TransactionStatus string

const (
	StatusPending           TransactionStatus = "PENDING"
	StatusPendingAmbiguous  TransactionStatus = "PENDING_AMBIGUOUS"
	StatusSuccess           TransactionStatus = "SUCCESS"
	StatusFailed            TransactionStatus = "FAILED"
	StatusExpired           TransactionStatus = "EXPIRED"
	StatusCancelled         TransactionStatus = "CANCELLED"
	StatusRefunded          TransactionStatus = "REFUNDED"
	StatusPartiallyRefunded TransactionStatus = "PARTIALLY_REFUNDED"
)

var (
	ErrNotFound               = errors.New("resource not found")
	ErrInvalidStateTransition = errors.New("invalid transaction state transition")
	ErrValidation             = errors.New("validation failed")
	ErrVendorUnavailable      = errors.New("vendor temporarily unavailable")
	ErrUnauthorized           = errors.New("unauthorized")
	ErrForbidden              = errors.New("forbidden")
	ErrReplayDetected         = errors.New("replay attack detected")
	ErrTimestampExpired       = errors.New("timestamp expired")
	ErrIdempotencyConflict    = errors.New("idempotency key reused with different payload")
	ErrIdempotencyInProgress  = errors.New("request with same idempotency key is in progress")
	ErrNoCallbackURL          = errors.New("transaction has no callback url")
	ErrRefundInProgress       = errors.New("a refund for this transaction is already being processed")
	ErrRefundUnresolved       = errors.New("an earlier refund for this transaction has no confirmed outcome yet")
	ErrRefundOutcomeUnknown   = errors.New("the vendor did not confirm the refund")
	ErrNotifyInProgress       = errors.New("a callback for this transaction is already being sent")
)

type Transaction struct {
	ID             uuid.UUID         `json:"id"`
	MerchantID     string            `json:"merchant_id"`
	OrderID        string            `json:"order_id"`
	IdempotencyKey string            `json:"idempotency_key"`
	VendorCode     string            `json:"vendor_code"`
	VendorRefID    string            `json:"vendor_ref_id,omitempty"`
	// VendorReferenceNo is the vendor's own number (see VendorCreateResponse.ReferenceNo).
	VendorReferenceNo string `json:"-"`
	Channel        string            `json:"channel"`
	Amount         int64             `json:"amount"`
	FeeAmount      int64             `json:"fee_amount"`
	RefundedAmount int64             `json:"refunded_amount"`
	Currency       string            `json:"currency"`
	Status         TransactionStatus `json:"status"`
	// PaymentCode is the raw instrument the customer pays with: the QR string (QRIS) or
	// the virtual account number. It is never a checkout link.
	PaymentCode   string `json:"payment_code,omitempty"`
	PaymentMethod string `json:"payment_method,omitempty"` // QRIS, VIRTUAL_ACCOUNT_BNI, CHECKOUT_LINK, ...
	// PaymentURL is a hosted checkout page, set only when the vendor returned one.
	PaymentURL string `json:"payment_url,omitempty"`
	// CallbackURL is where notifications for this payment go. Snapshot at creation.
	CallbackURL string     `json:"callback_url,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	PaidAt     *time.Time `json:"paid_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// VendorRef is how the vendor knows this payment.
func (t *Transaction) VendorRef() VendorPaymentRef {
	return VendorPaymentRef{VendorRefID: t.VendorRefID, ReferenceNo: t.VendorReferenceNo}
}

type Merchant struct {
	ID               string
	Name             string
	APIKey           string
	HMACSecretEnc    []byte
	WebhookURL       string
	WebhookSecretEnc []byte
	Status           string
}

type OutboxEvent struct {
	ID            uuid.UUID
	AggregateType string
	AggregateID   uuid.UUID
	EventType     string
	Payload       []byte
	Status        string
	RetryCount    int
	NextRetryAt   time.Time
	CreatedAt     time.Time
}

func (s TransactionStatus) CanTransitionTo(next TransactionStatus) bool {
	switch s {
	case StatusPending:
		return next == StatusSuccess || next == StatusFailed || next == StatusExpired || next == StatusCancelled
	case StatusPendingAmbiguous:
		return next == StatusSuccess || next == StatusFailed || next == StatusPending
	case StatusSuccess:
		return next == StatusPartiallyRefunded || next == StatusRefunded
	case StatusPartiallyRefunded:
		return next == StatusPartiallyRefunded || next == StatusRefunded
	default:
		return false
	}
}
