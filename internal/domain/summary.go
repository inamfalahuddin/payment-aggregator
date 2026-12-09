package domain

import (
	"time"

	"github.com/google/uuid"
)

// Balance buckets and entry directions for summary.balance_ledger.
const (
	BucketActive = "ACTIVE"
	BucketSettle = "SETTLE"

	DirectionCredit = "CREDIT"
	DirectionDebit  = "DEBIT"
)

// SettleHistory is one status change of a settlement or disbursement.
type SettleHistory struct {
	OutboundID  uuid.UUID
	FromStatus  string
	ToStatus    string
	Attempt     int
	VendorRefID string
	LastError   string
	CreatedAt   time.Time
}

// BalanceEntry is one credit or debit to a merchant's balance bucket. Amount is
// always positive; Direction says which way it moves.
type BalanceEntry struct {
	MerchantID    string
	Direction     string
	Bucket        string
	Amount        int64
	ReferenceType string
	ReferenceID   string
	Description   string
}
