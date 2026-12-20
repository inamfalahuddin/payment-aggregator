package domain

import "github.com/google/uuid"

// Refund is one refund of a payment. Its ID is the refund number sent to the vendor and
// stays the same when the refund is tried again.
type Refund struct {
	ID            uuid.UUID
	TransactionID uuid.UUID
	VendorCode    string
	Amount        int64
	Reason        string
	// Resumed is true when an earlier try ended without a clear answer.
	Resumed bool
}

// StatusAfterRefund is the payment status once amount more has been refunded.
func (t *Transaction) StatusAfterRefund(amount int64) TransactionStatus {
	if t.RefundedAmount+amount >= t.Amount {
		return StatusRefunded
	}
	return StatusPartiallyRefunded
}
