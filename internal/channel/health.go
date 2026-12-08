package channel

import (
	"context"
	"errors"
	"sync"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"
)

// Health is the automatic health check used by channel routing. A vendor that
// fails Threshold times in a row is skipped for Cooldown, so new payments go to
// the next vendor instead of waiting on a vendor that is down. The first call
// after the cooldown is allowed through; if it fails, the vendor is skipped
// again. A success clears the failure count.
type Health struct {
	mu        sync.Mutex
	now       func() time.Time
	threshold int
	cooldown  time.Duration
	vendors   map[string]*vendorHealth
}

type vendorHealth struct {
	consecutiveFailures int
	unhealthyUntil      time.Time
	lastError           string
	lastErrorAt         time.Time
}

// HealthStatus is the read-only view of one vendor, served to the dashboard.
type HealthStatus struct {
	Vendor              string `json:"vendor"`
	Healthy             bool   `json:"healthy"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	UnhealthyUntil      int64  `json:"unhealthy_until"` // unix seconds, 0 when healthy
	LastError           string `json:"last_error,omitempty"`
	LastErrorAt         int64  `json:"last_error_at"` // unix seconds, 0 when never failed
}

// NewHealth returns a tracker. A nil now uses time.Now.
func NewHealth(threshold int, cooldown time.Duration, now func() time.Time) *Health {
	if threshold < 1 {
		threshold = 1
	}
	if now == nil {
		now = time.Now
	}
	return &Health{
		now:       now,
		threshold: threshold,
		cooldown:  cooldown,
		vendors:   make(map[string]*vendorHealth),
	}
}

// Healthy reports whether a vendor may receive new payments right now.
// A vendor that has never failed is healthy.
func (h *Health) Healthy(vendor string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.vendors[vendor]
	if !ok {
		return true
	}
	return !h.now().Before(v.unhealthyUntil)
}

// Record stores the outcome of one call to a vendor. Only failures that show
// the vendor is not answering count: unavailable/open circuit, transient errors
// and timeouts. Business rejections and cancelled client contexts do not.
func (h *Health) Record(vendor string, err error) {
	if err == nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		if v, ok := h.vendors[vendor]; ok {
			v.consecutiveFailures = 0
			v.unhealthyUntil = time.Time{}
		}
		return
	}
	if !isHealthFailure(err) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.vendors[vendor]
	if !ok {
		v = &vendorHealth{}
		h.vendors[vendor] = v
	}
	now := h.now()
	v.consecutiveFailures++
	v.lastError = err.Error()
	v.lastErrorAt = now
	if v.consecutiveFailures >= h.threshold {
		v.unhealthyUntil = now.Add(h.cooldown)
	}
}

// Snapshot returns the status of the given vendors in the order they are passed.
func (h *Health) Snapshot(vendors []string) []HealthStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	out := make([]HealthStatus, 0, len(vendors))
	for _, code := range vendors {
		st := HealthStatus{Vendor: code, Healthy: true}
		if v, ok := h.vendors[code]; ok {
			st.ConsecutiveFailures = v.consecutiveFailures
			st.LastError = v.lastError
			if !v.lastErrorAt.IsZero() {
				st.LastErrorAt = v.lastErrorAt.Unix()
			}
			if now.Before(v.unhealthyUntil) {
				st.Healthy = false
				st.UnhealthyUntil = v.unhealthyUntil.Unix()
			}
		}
		out = append(out, st)
	}
	return out
}

func isHealthFailure(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	return errors.Is(err, domain.ErrVendorUnavailable) ||
		errors.Is(err, context.DeadlineExceeded) ||
		resilience.IsTransient(err)
}
