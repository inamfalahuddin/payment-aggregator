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

type PaymentVendor interface {
	Code() string
	CreatePayment(ctx context.Context, req VendorCreateRequest) (VendorCreateResponse, error)
	GetPaymentStatus(ctx context.Context, vendorRefID string) (TransactionStatus, error)
	CancelPayment(ctx context.Context, vendorRefID string) error
	RefundPayment(ctx context.Context, vendorRefID string, amount int64, reason string) error
	VerifyWebhook(headers map[string]string, rawBody []byte) error
	ParseWebhook(rawBody []byte) (VendorWebhookEvent, error)
}
