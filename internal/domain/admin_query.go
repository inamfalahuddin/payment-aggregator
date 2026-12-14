package domain

import "time"

// TxListItem is one transaction as shown in the admin transaction list.
type TxListItem struct {
	ID             string     `json:"id"`
	MerchantID     string     `json:"merchant_id"`
	OrderID        string     `json:"order_id"`
	Channel        string     `json:"channel"`
	VendorCode     string     `json:"vendor_code"`
	VendorRefID    string     `json:"vendor_ref_id"`
	Currency       string     `json:"currency"`
	Status         string     `json:"status"`
	Amount         int64      `json:"amount"`
	FeeAmount      int64      `json:"fee_amount"`
	RefundedAmount int64      `json:"refunded_amount"`
	CreatedAt      time.Time  `json:"created_at"`
	PaidAt         *time.Time `json:"paid_at,omitempty"`
	SettledAt      *time.Time `json:"settled_at,omitempty"`
	SettledTaskID  *string    `json:"settled_task_id,omitempty"`
	CallbackURL    string     `json:"callback_url"`
	LastCallback   *CallbackSummary `json:"last_callback"`
}

// ChannelSummary aggregates transactions of one payment channel in a time window.
type ChannelSummary struct {
	Channel        string `json:"channel"`
	Total          int64  `json:"total"`
	Success        int64  `json:"success"`
	Pending        int64  `json:"pending"`
	Failed         int64  `json:"failed"`
	GMVSuccess     int64  `json:"gmv_success"`
	FeeSuccess     int64  `json:"fee_success"`
	RefundedAmount int64  `json:"refunded_amount"`
}

// ExchangeListItem is one logged HTTP exchange without its bodies.
type ExchangeListItem struct {
	ID         int64     `json:"id"`
	RequestID  string    `json:"request_id"`
	MerchantID string    `json:"merchant_id"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	RemoteIP   string    `json:"remote_ip"`
	StatusCode int       `json:"status_code"`
	LatencyMs  float64   `json:"latency_ms"`
	CreatedAt  time.Time `json:"created_at"`
}

// ExchangeDetail is one logged exchange with headers and bodies. Secret
// headers were redacted before they were stored.
type ExchangeDetail struct {
	ExchangeListItem
	RequestHeaders        []HeaderPair `json:"request_headers"`
	ResponseHeaders       []HeaderPair `json:"response_headers"`
	RequestBody           string       `json:"request_body"`
	RequestBodyTruncated  bool         `json:"request_body_truncated"`
	ResponseBody          string       `json:"response_body"`
	ResponseBodyTruncated bool         `json:"response_body_truncated"`
}

// OutboundListItem is one settlement or disbursement (transaction.outbound) in the admin list.
// The destination account number is left out on purpose; only the bank code is shown.
type OutboundListItem struct {
	ID              string    `json:"id"`
	Type            string    `json:"type"`
	MerchantID      string    `json:"merchant_id"`
	VendorCode      string    `json:"vendor_code"`
	PeriodDate      time.Time `json:"period_date"`
	GrossAmount     int64     `json:"gross_amount"`
	FeeAmount       int64     `json:"fee_amount"`
	NetAmount       int64     `json:"net_amount"`
	Currency        string    `json:"currency"`
	DestinationBank string    `json:"destination_bank_code"`
	Status          string    `json:"status"`
	Attempt         int       `json:"attempt"`
	VendorRefID     string    `json:"vendor_ref_id"`
	LastError       string    `json:"last_error"`
	CreatedAt       time.Time `json:"created_at"`
	CallbackURL     string    `json:"callback_url"`
	LastCallback    *CallbackSummary `json:"last_callback"`
}

// TxFilter selects incoming transactions (transaction.inbound).
//
// The time range is [From, To) on created_at. When PaidFrom or PaidTo is set, the range is
// instead [PaidFrom, PaidTo) on paid_at, and only paid rows match. Empty Channel, Vendor,
// Status or Search means any. Search matches order_id, id or vendor_ref_id (substring).
//
// Before is the keyset cursor: only rows older than (BeforeTime, BeforeID) are returned.
type TxFilter struct {
	From, To   time.Time
	PaidFrom   *time.Time
	PaidTo     *time.Time
	Channel    string
	Vendor     string
	Status     string
	Search     string
	Limit      int
	BeforeTime *time.Time
	BeforeID   string
}

// OutboundFilter selects settlements and disbursements in [From, To) on created_at.
// Empty Vendor or Status means any. Before is the keyset cursor, as in TxFilter.
type OutboundFilter struct {
	From, To   time.Time
	Vendor     string
	Status     string
	Limit      int
	BeforeTime *time.Time
	BeforeID   string
}

// ExchangeFilter selects logged exchanges in [From, To) with status_code >= MinStatus.
// BeforeID > 0 returns only rows with a smaller id.
type ExchangeFilter struct {
	From, To  time.Time
	MinStatus int
	Limit     int
	BeforeID  int64
}
