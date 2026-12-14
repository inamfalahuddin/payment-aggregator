package domain

import "time"

// CallbackDirection says which money table a notification belongs to.
type CallbackDirection string

const (
	CallbackInbound  CallbackDirection = "INBOUND"  // transaction.inbound (payment)
	CallbackOutbound CallbackDirection = "OUTBOUND" // transaction.outbound (settlement / disbursement)
)

// CallbackTrigger says how a notification was started.
type CallbackTrigger string

const (
	CallbackTriggerAuto   CallbackTrigger = "AUTO"   // status change, delivered by the worker
	CallbackTriggerManual CallbackTrigger = "MANUAL" // operator pressed Notify
)

// CallbackState is the lifecycle of one notification (see data-model.md, state transitions).
type CallbackState string

const (
	CallbackPending    CallbackState = "PENDING"
	CallbackSending    CallbackState = "SENDING"
	CallbackSent       CallbackState = "SENT"
	CallbackFailed     CallbackState = "FAILED"
	CallbackSuperseded CallbackState = "SUPERSEDED"
)

// CallbackRetrySchedule is the delay before each automatic retry: attempt n that fails
// waits CallbackRetrySchedule[n-1] before attempt n+1. Six attempts in total (research.md R3).
var CallbackRetrySchedule = []time.Duration{
	1 * time.Minute,
	10 * time.Minute,
	1 * time.Hour,
	6 * time.Hour,
	18 * time.Hour,
}

// CallbackMaxAutoAttempts is the number of attempts an automatic notification gets.
const CallbackMaxAutoAttempts = 6

// MerchantCallback is one notification (event) for one transaction.
type MerchantCallback struct {
	ID                    string
	Direction             CallbackDirection
	TransactionID         string
	TransactionCreatedAt  *time.Time
	MerchantID            string
	EventKey              string
	StatusAtEvent         string
	CallbackURL           string
	Trigger               CallbackTrigger
	Actor                 string
	State                 CallbackState
	AttemptCount          int
	MaxAttempts           int
	NextAttemptAt         time.Time
	LockedUntil           *time.Time
	LastHTTPStatus        *int
	LastError             string
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

// CallbackAttempt is one HTTP try of a notification.
type CallbackAttempt struct {
	ID           int64
	CallbackID   string
	AttemptNo    int
	URL          string
	RequestBody  string
	HTTPStatus   *int
	ResponseBody string
	Error        string
	DurationMs   int
	CreatedAt    time.Time
}

// CallbackSummary is the latest notification result shown in list views.
type CallbackSummary struct {
	State          CallbackState `json:"state"`
	HTTPStatus     *int          `json:"http_status"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

// CallbackPayload is the body sent to the merchant for a payment (contracts/merchant-callback.md).
type CallbackPayload struct {
	CallbackID string               `json:"callback_id"`
	Type       string               `json:"type"`
	Trigger    CallbackTrigger      `json:"trigger"`
	EventTime  time.Time            `json:"event_time"`
	Data       CallbackPaymentData  `json:"data"`
}

// CallbackPaymentData is the data block for PAYMENT notifications.
type CallbackPaymentData struct {
	TransactionID  string     `json:"transaction_id"`
	OrderID        string     `json:"order_id"`
	Status         string     `json:"status"`
	Amount         int64      `json:"amount"`
	FeeAmount      int64      `json:"fee_amount"`
	RefundedAmount int64      `json:"refunded_amount"`
	Currency       string     `json:"currency"`
	Channel        string     `json:"channel"`
	PaymentMethod  string     `json:"payment_method,omitempty"`
	PaidAt         *time.Time `json:"paid_at,omitempty"`
}

// CallbackSettlementPayload is the body for SETTLEMENT and DISBURSE notifications.
// The destination account number is never included.
type CallbackSettlementPayload struct {
	CallbackID string                  `json:"callback_id"`
	Type       string                  `json:"type"`
	Trigger    CallbackTrigger         `json:"trigger"`
	EventTime  time.Time               `json:"event_time"`
	Data       CallbackSettlementData  `json:"data"`
}

// CallbackSettlementData is the data block for SETTLEMENT / DISBURSE notifications.
type CallbackSettlementData struct {
	TransactionID       string    `json:"transaction_id"`
	PeriodDate          string    `json:"period_date"`
	Status              string    `json:"status"`
	GrossAmount         int64     `json:"gross_amount"`
	FeeAmount           int64     `json:"fee_amount"`
	NetAmount           int64     `json:"net_amount"`
	Currency            string    `json:"currency"`
	DestinationBankCode string    `json:"destination_bank_code,omitempty"`
}
