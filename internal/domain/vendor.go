package domain

import "context"

type VendorCreateRequest struct {
	TransactionID  string
	OrderID        string
	IdempotencyKey string
	Amount         int64
	Currency       string
	Channel        string
	CustomerName   string
	CustomerEmail  string
}

type VendorCreateResponse struct {
	VendorRefID string
	// ReferenceNo is the vendor's own number, when later calls need it next to VendorRefID.
	ReferenceNo string
	Status      TransactionStatus
	// PaymentCode is the raw QR string or virtual account number. Never a checkout link.
	PaymentCode   string
	PaymentMethod string
	// PaymentURL is a hosted checkout page, only when the vendor returned one.
	PaymentURL string
	ExpiresAt  int64
}

type VendorWebhookEvent struct {
	VendorCode  string
	VendorRefID string
	OrderID     string
	Status      TransactionStatus
	PaidAmount  int64
	RawPayload  []byte
}

// VendorPaymentRef identifies a payment at the vendor.
type VendorPaymentRef struct {
	VendorRefID string
	ReferenceNo string // empty when the vendor has none, or never answered the create call
}

type VendorRefundRequest struct {
	VendorPaymentRef
	// RefundNo is unique for each refund and the same for every try of it.
	RefundNo string
	Amount   int64
	Reason   string
	// Resumed: an earlier try with this RefundNo got no clear answer.
	Resumed bool
	// AlreadyRefunded is the total of the earlier, completed refunds.
	AlreadyRefunded int64
}

// RefundRetrier is implemented by vendors that recognise a repeated RefundNo, so a refund
// with an unknown outcome can be sent again without paying twice.
type RefundRetrier interface {
	RefundRetrySafe() bool
}

// ChannelChecker is implemented by vendors that know which channel codes they can serve.
// It is asked only for a channel without its own configuration.
type ChannelChecker interface {
	SupportsChannel(code string) bool
}

type PaymentVendor interface {
	Code() string
	CreatePayment(ctx context.Context, req VendorCreateRequest) (VendorCreateResponse, error)
	GetPaymentStatus(ctx context.Context, ref VendorPaymentRef) (TransactionStatus, error)
	CancelPayment(ctx context.Context, ref VendorPaymentRef) error
	// RefundPayment returns a resilience.TransientError when the refund may have gone through.
	RefundPayment(ctx context.Context, req VendorRefundRequest) error
	VerifyWebhook(headers map[string]string, rawBody []byte) error
	ParseWebhook(rawBody []byte) (VendorWebhookEvent, error)
}
