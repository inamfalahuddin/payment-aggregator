package domain

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Vendor call log statuses.
const (
	VendorCallSuccess = "SUCCESS"
	VendorCallFailed  = "FAILED"
)

// VendorCallLog is one call to a payment vendor, successful or not. A retried
// call produces one entry per attempt. Each vendor keeps its own log table, so
// the history of one gateway can be read without touching the merchant-facing
// transactions table.
type VendorCallLog struct {
	TransactionID uuid.UUID
	OrderID       string
	Operation     string // CREATE_PAYMENT
	Attempt       int    // 1-based
	Channel       string
	Amount        int64
	Currency      string
	Status        string // VendorCallSuccess or VendorCallFailed
	VendorRefID   string
	HTTPStatus    int // 0 when the vendor gave no HTTP status
	ErrorMessage  string
	Retryable     bool
	LatencyMs     float64
	CreatedAt     time.Time

	// The raw HTTP exchange with the vendor. Secret headers are redacted, and
	// CurlCommand is a one-line curl that reproduces the request.
	RequestMethod   string
	RequestURL      string
	RequestHeaders  []HeaderPair
	RequestBody     []byte
	ResponseHeaders []HeaderPair
	ResponseBody    []byte
	CurlCommand     string
}

// VendorCallItem is one logged vendor call attempt of a transaction, as shown in
// the admin dashboard. Bodies are the stored text (secrets already redacted).
type VendorCallItem struct {
	Vendor        string    `json:"vendor"`
	Operation     string    `json:"operation"`
	Attempt       int       `json:"attempt"`
	Status        string    `json:"status"`
	HTTPStatus    int       `json:"http_status"`
	ErrorMessage  string    `json:"error_message"`
	Retryable     bool      `json:"retryable"`
	LatencyMs     float64   `json:"latency_ms"`
	VendorRefID   string    `json:"vendor_ref_id"`
	CreatedAt     time.Time `json:"created_at"`
	RequestMethod string    `json:"request_method"`
	RequestURL    string    `json:"request_url"`
	RequestBody   string    `json:"request_body"`
	ResponseBody  string    `json:"response_body"`
	CurlCommand   string    `json:"curl_command"`
}

// VendorHTTPExchange is the raw HTTP request and response of one vendor call,
// filled in by the HTTP transport the vendor client uses. The registry puts a
// fresh one into the context of each attempt.
type VendorHTTPExchange struct {
	Method          string
	URL             string
	RequestHeaders  []HeaderPair
	RequestBody     []byte
	StatusCode      int // 0 when no response was received
	ResponseHeaders []HeaderPair
	ResponseBody    []byte
}

type vendorExchangeKey struct{}

// WithVendorHTTPExchange returns a context that carries rec to the HTTP transport.
func WithVendorHTTPExchange(ctx context.Context, rec *VendorHTTPExchange) context.Context {
	return context.WithValue(ctx, vendorExchangeKey{}, rec)
}

// VendorHTTPExchangeFrom returns the recorder in ctx, or nil when there is none.
func VendorHTTPExchangeFrom(ctx context.Context) *VendorHTTPExchange {
	rec, _ := ctx.Value(vendorExchangeKey{}).(*VendorHTTPExchange)
	return rec
}

// IsSecretHeader reports whether a header value must not be stored in clear text.
func IsSecretHeader(name string) bool {
	switch strings.ToLower(name) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie",
		"x-api-key", "x-signature", "signature", "x-callback-token",
		"client-secret", "x-client-secret", "x-partner-key":
		return true
	}
	return false
}

// VendorCallLogger stores vendor call logs. Implementations must be safe for
// concurrent use.
type VendorCallLogger interface {
	LogVendorCall(ctx context.Context, vendorCode string, l VendorCallLog) error
}

// VendorCallbackLog is one callback a vendor sent to us, accepted or rejected. It
// keeps the raw request so the callback can be inspected or replayed.
type VendorCallbackLog struct {
	VendorRefID  string // empty when the body could not be parsed
	EventStatus  string // status the callback carried; empty when unknown
	Accepted     bool   // true when the callback was verified and applied
	HTTPStatus   int    // status returned to the vendor
	ErrorCode    string // e.g. UNAUTHORIZED, VALIDATION_ERROR; empty when accepted
	ErrorMessage string

	RequestMethod   string
	RequestURL      string
	RequestHeaders  []HeaderPair // secret headers redacted as [REDACTED]
	RequestBody     []byte
	ResponseHeaders []HeaderPair
	ResponseBody    []byte
	CurlCommand     string
	CreatedAt       time.Time
}

// VendorCallbackLogger stores vendor callbacks. Implementations must be safe for
// concurrent use.
type VendorCallbackLogger interface {
	LogVendorCallback(ctx context.Context, vendorCode string, l VendorCallbackLog) error
}
