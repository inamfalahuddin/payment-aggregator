package vendor

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/observability"
	"payment-aggregator/internal/resilience"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sony/gobreaker/v2"
)

type Entry struct {
	Vendor   domain.PaymentVendor
	Breaker  *resilience.CircuitBreaker
	Bulkhead *resilience.Bulkhead
	Routes   RouteFunc
}

type Registry struct {
	mu          sync.RWMutex
	entries     map[string]*Entry
	metrics     *observability.Metrics
	defaultCode string
	callLog     domain.VendorCallLogger
}

// SetCallLogger makes every vendor call attempt get logged. Without a logger,
// calls are not logged. Call it once at startup, before serving payments.
func (r *Registry) SetCallLogger(l domain.VendorCallLogger) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.callLog = l
}

// Resolve returns the vendor code for a merchant's preferred vendor. Unknown or
// disabled preferences fall back to the configured default, which is the same
// fallback behaviour the service had when vendors were hardcoded.
func (r *Registry) Resolve(preferred string) string {
	code := strings.ToUpper(strings.TrimSpace(preferred))
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.entries[code]; ok {
		return code
	}
	return r.defaultCode
}

func NewRegistry(metrics *observability.Metrics) *Registry {
	return &Registry{
		entries: make(map[string]*Entry),
		metrics: metrics,
	}
}

func (r *Registry) Register(v domain.PaymentVendor, maxConcurrent int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	code := v.Code()
	cb := resilience.NewCircuitBreaker(code, func(vendorCode string, state gobreaker.State) {
		if r.metrics != nil {
			r.metrics.CircuitBreakerState.WithLabelValues(vendorCode).Set(float64(state))
		}
	})
	r.entries[code] = &Entry{
		Vendor:   v,
		Breaker:  cb,
		Bulkhead: resilience.NewBulkhead(maxConcurrent),
	}
	if r.metrics != nil {
		r.metrics.CircuitBreakerState.WithLabelValues(code).Set(float64(gobreaker.StateClosed))
	}
}

func (r *Registry) Get(code string) (*Entry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.entries[code]
	if !ok {
		return nil, fmt.Errorf("%w: unknown vendor %s", domain.ErrValidation, code)
	}
	return entry, nil
}

func (r *Registry) ExecuteCreatePayment(ctx context.Context, code string, req domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	entry, err := r.Get(code)
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}

	if err := entry.Bulkhead.Acquire(ctx); err != nil {
		return domain.VendorCreateResponse{}, fmt.Errorf("%w: %v", domain.ErrVendorUnavailable, err)
	}
	defer entry.Bulkhead.Release()

	start := time.Now()
	var resp domain.VendorCreateResponse
	attempt := 0
	err = entry.Breaker.Execute(func() error {
		return resilience.RetryWithFullJitter(ctx, 3, 100*time.Millisecond, 2*time.Second, func() error {
			attempt++
			callStart := time.Now()
			var callErr error
			exchange := &domain.VendorHTTPExchange{}
			resp, callErr = entry.Vendor.CreatePayment(domain.WithVendorHTTPExchange(ctx, exchange), req)
			r.logVendorCall(ctx, code, req, attempt, callStart, resp, callErr, exchange)
			return callErr
		})
	})

	if r.metrics != nil {
		outcome := "ok"
		if err != nil {
			outcome = "error"
		}
		r.metrics.VendorCallDuration.WithLabelValues(code, "create_payment", outcome).Observe(time.Since(start).Seconds())
	}

	if errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests) {
		return domain.VendorCreateResponse{}, fmt.Errorf("%w: circuit open for %s", domain.ErrVendorUnavailable, code)
	}
	return resp, err
}

// logVendorCall records one call attempt. A failed write is logged and does not
// change the payment result: the vendor has already answered, and the caller
// must still see that answer.
func (r *Registry) logVendorCall(ctx context.Context, code string, req domain.VendorCreateRequest, attempt int, started time.Time, resp domain.VendorCreateResponse, callErr error, exchange *domain.VendorHTTPExchange) {
	r.mu.RLock()
	logger := r.callLog
	r.mu.RUnlock()
	if logger == nil {
		return
	}

	txID, _ := uuid.Parse(req.TransactionID)
	entry := domain.VendorCallLog{
		TransactionID: txID,
		OrderID:       req.OrderID,
		Operation:     "CREATE_PAYMENT",
		Attempt:       attempt,
		Channel:       req.Channel,
		Amount:        req.Amount,
		Currency:      req.Currency,
		Status:        domain.VendorCallSuccess,
		VendorRefID:   resp.VendorRefID,
		LatencyMs:     float64(time.Since(started).Microseconds()) / 1000,
		CreatedAt:     started.UTC(),
	}
	if exchange != nil && exchange.URL != "" {
		entry.RequestMethod = exchange.Method
		entry.RequestURL = exchange.URL
		entry.RequestHeaders = exchange.RequestHeaders
		entry.RequestBody = exchange.RequestBody
		entry.ResponseHeaders = exchange.ResponseHeaders
		entry.ResponseBody = exchange.ResponseBody
		entry.HTTPStatus = exchange.StatusCode
		entry.CurlCommand = domain.CurlOneLine(exchange.Method, exchange.URL, exchange.RequestHeaders, exchange.RequestBody)
	}
	if callErr != nil {
		entry.Status = domain.VendorCallFailed
		entry.VendorRefID = ""
		entry.ErrorMessage = callErr.Error()
		entry.Retryable = resilience.IsTransient(callErr)
		var te *resilience.TransientError
		if errors.As(callErr, &te) && entry.HTTPStatus == 0 {
			entry.HTTPStatus = te.StatusCode
		}
	}

	// The write must outlive a cancelled request. The vendor may already have
	// accepted the payment, and that call has to stay on record.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := logger.LogVendorCall(writeCtx, code, entry); err != nil {
		log.Error().Err(err).Str("vendor", code).Str("transaction_id", req.TransactionID).
			Int("attempt", attempt).Msg("vendor call log not stored")
	}
}

func (r *Registry) SetCircuitState(code, action string) error {
	entry, err := r.Get(code)
	if err != nil {
		return err
	}
	switch action {
	case "FORCE_OPEN":
		entry.Breaker.SetForceOpen(true)
	case "RESET":
		entry.Breaker.SetForceOpen(false)
	default:
		return fmt.Errorf("%w: invalid circuit action %s", domain.ErrValidation, action)
	}
	if r.metrics != nil {
		r.metrics.CircuitBreakerState.WithLabelValues(code).Set(float64(entry.Breaker.State()))
	}
	return nil
}

// Codes returns the codes of every registered vendor, sorted.
func (r *Registry) Codes() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	codes := make([]string, 0, len(r.entries))
	for code := range r.entries {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	return codes
}

// IsRegistered reports whether a vendor code is loaded in this process.
// SupportsChannel asks the vendor whether it serves the channel. known is false when the
// vendor does not say.
func (r *Registry) SupportsChannel(code, channel string) (supported, known bool) {
	entry, err := r.Get(code)
	if err != nil {
		return false, false
	}
	c, ok := entry.Vendor.(domain.ChannelChecker)
	if !ok {
		return false, false
	}
	return c.SupportsChannel(channel), true
}

func (r *Registry) IsRegistered(code string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.entries[strings.ToUpper(strings.TrimSpace(code))]
	return ok
}

// CircuitStates returns the circuit breaker state name per vendor: CLOSED,
// HALF_OPEN or OPEN. A force-opened circuit reports OPEN.
func (r *Registry) CircuitStates() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]string, len(r.entries))
	for code, entry := range r.entries {
		out[code] = circuitStateName(entry.Breaker.State())
	}
	return out
}

func circuitStateName(s gobreaker.State) string {
	switch s {
	case gobreaker.StateOpen:
		return "OPEN"
	case gobreaker.StateHalfOpen:
		return "HALF_OPEN"
	default:
		return "CLOSED"
	}
}
