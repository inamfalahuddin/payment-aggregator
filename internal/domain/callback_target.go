package domain

import "time"

// CallbackTarget is the transaction data a notification is built from, together with the
// merchant's callback address and encrypted signing secret. Loaded when a job is sent.
type CallbackTarget struct {
	Direction     CallbackDirection
	TransactionID string
	MerchantID    string
	CallbackURL   string
	SecretEnc     []byte
	CreatedAt     time.Time // inbound only

	// Payment fields (inbound).
	OrderID        string
	Channel        string
	PaymentMethod  string
	Amount         int64
	FeeAmount      int64
	RefundedAmount int64
	PaidAt         *time.Time

	// Settlement fields (outbound).
	Type                string
	PeriodDate          time.Time
	GrossAmount         int64
	NetAmount           int64
	DestinationBankCode string

	// Status now. The notification sends the status of its own event, see MerchantCallback.StatusAtEvent.
	Status   string
	Currency string
}
