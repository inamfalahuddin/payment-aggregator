package channel

import (
	"context"
	"errors"
	"fmt"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"
)

// Executor performs one create-payment call against a single vendor.
type Executor func(ctx context.Context, vendor string) (domain.VendorCreateResponse, error)

// Attempt records what happened to one vendor during dispatch.
type Attempt struct {
	Vendor  string
	Skipped bool  // true when the vendor was unhealthy and not called
	Err     error // nil for the successful attempt
}

// Outcome is the result of Dispatch. Vendor is the last vendor that was called,
// or the one that produced the response on success. When Dispatch stops on an
// error, Response holds at most the vendor reference, for reconciliation.
type Outcome struct {
	Vendor   string
	Response domain.VendorCreateResponse
	Attempts []Attempt
}

// Dispatch tries candidates in priority order and returns the first success.
//
// Vendors that the health check marks unhealthy are skipped. If every candidate
// is unhealthy, they are tried anyway in priority order, so a stale health state
// cannot refuse all payments.
//
// Failover to the next vendor happens only when the request was certainly not
// processed by the failing vendor: the circuit is open or the vendor is
// saturated (ErrVendorUnavailable), or the vendor answered 429 or 503. Any other
// error, including a timeout, stops dispatch and is returned unchanged. A
// timeout may mean the vendor already created the payment, so retrying it on
// another vendor could charge the customer twice. The caller then records the
// payment as PENDING_AMBIGUOUS for reconciliation.
func Dispatch(ctx context.Context, candidates []string, health *Health, exec Executor) (Outcome, error) {
	var out Outcome
	if len(candidates) == 0 {
		return out, fmt.Errorf("%w: no vendor available for channel", domain.ErrVendorUnavailable)
	}

	tryList := make([]string, 0, len(candidates))
	var skipped []Attempt
	for _, code := range candidates {
		if health.Healthy(code) {
			tryList = append(tryList, code)
		} else {
			skipped = append(skipped, Attempt{Vendor: code, Skipped: true})
		}
	}
	if len(tryList) == 0 {
		tryList = candidates
		skipped = nil
	}
	out.Attempts = append(out.Attempts, skipped...)

	var lastErr error
	for _, code := range tryList {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		resp, err := exec(ctx, code)
		health.Record(code, err)
		out.Vendor = code
		if err == nil {
			out.Response = resp
			out.Attempts = append(out.Attempts, Attempt{Vendor: code})
			return out, nil
		}
		out.Attempts = append(out.Attempts, Attempt{Vendor: code, Err: err})
		if !shouldFailover(err) {
			// The vendor may hold the payment. Keep the reference it can be found by.
			out.Response = resp
			return out, err
		}
		lastErr = err
	}
	return out, fmt.Errorf("%w: all vendors for channel failed: %v", domain.ErrVendorUnavailable, lastErr)
}

// shouldFailover reports whether the vendor certainly did not process the request.
func shouldFailover(err error) bool {
	if errors.Is(err, domain.ErrVendorUnavailable) {
		return true
	}
	var te *resilience.TransientError
	if errors.As(err, &te) {
		return te.StatusCode == 429 || te.StatusCode == 503
	}
	return false
}
