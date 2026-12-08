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

// TxFilter selects transactions in [From, To). Empty Channel or Status means any.
// Before is the keyset cursor: only rows older than (BeforeTime, BeforeID) are returned.
type TxFilter struct {
	From, To   time.Time
	Channel    string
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
