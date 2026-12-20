package channel

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/observability"
)

// Store reads channel configuration. The postgres repository implements it.
type Store interface {
	ListChannels(ctx context.Context) ([]domain.Channel, error)
}

// VendorExecutor is the part of the vendor registry the router needs.
type VendorExecutor interface {
	Resolve(preferred string) string
	IsRegistered(code string) bool
	SupportsChannel(vendor, channel string) (supported, known bool)
	ExecuteCreatePayment(ctx context.Context, code string, req domain.VendorCreateRequest) (domain.VendorCreateResponse, error)
}

// Router decides which vendors serve a payment and dispatches it with failover.
// Channel configuration is cached for a short TTL, so the database is not read
// on every payment; Invalidate makes the next payment reload it at once.
type Router struct {
	store   Store
	exec    VendorExecutor
	health  *Health
	metrics *observability.Metrics
	ttl     time.Duration
	now     func() time.Time

	loadMu   sync.Mutex // serializes reloads
	mu       sync.RWMutex
	routes   map[string][]string // channel code -> enabled, registered vendors by priority
	codes    map[string]bool     // every configured channel code, also disabled ones
	loadedAt time.Time
	loaded   bool
	stale    bool
}

// NewRouter returns a router. metrics may be nil.
func NewRouter(store Store, exec VendorExecutor, health *Health, metrics *observability.Metrics, ttl time.Duration) *Router {
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	return &Router{
		store:   store,
		exec:    exec,
		health:  health,
		metrics: metrics,
		ttl:     ttl,
		now:     time.Now,
		routes:  make(map[string][]string),
	}
}

// Health exposes the health tracker for the admin API.
func (r *Router) Health() *Health { return r.health }

// Invalidate marks the cached configuration stale. Call it after a channel changes.
func (r *Router) Invalidate() {
	r.mu.Lock()
	r.stale = true
	r.mu.Unlock()
}

// Candidates returns the vendors to try for a channel, in order. The merchant's
// preferred vendor goes first when it is one of the channel's vendors. A channel
// with no enabled configuration falls back to the registry default, if that vendor
// serves it. No candidates means the channel is unknown.
func (r *Router) Candidates(ctx context.Context, channelCode, preferred string) []string {
	r.refreshIfNeeded(ctx)

	code := strings.ToUpper(strings.TrimSpace(channelCode))
	r.mu.RLock()
	configured := r.routes[code]
	// Without any configuration we cannot tell which channels are meant to exist.
	listed := len(r.codes) == 0 || r.codes[code]
	r.mu.RUnlock()
	if len(configured) == 0 {
		vendor := r.exec.Resolve(preferred)
		supported, known := r.exec.SupportsChannel(vendor, code)
		if known && !supported || !known && !listed {
			return nil
		}
		return []string{vendor}
	}

	pref := strings.ToUpper(strings.TrimSpace(preferred))
	out := make([]string, 0, len(configured))
	for _, v := range configured {
		if v == pref {
			out = append([]string{v}, out...)
			continue
		}
		out = append(out, v)
	}
	return out
}

// Dispatch creates a payment on the channel's vendors with failover.
func (r *Router) Dispatch(ctx context.Context, req domain.VendorCreateRequest, preferred string) (Outcome, error) {
	candidates := r.Candidates(ctx, req.Channel, preferred)
	if len(candidates) == 0 {
		return Outcome{}, fmt.Errorf("%w: channel %q is not available", domain.ErrValidation, req.Channel)
	}
	outcome, err := Dispatch(ctx, candidates, r.health, func(ctx context.Context, vendor string) (domain.VendorCreateResponse, error) {
		return r.exec.ExecuteCreatePayment(ctx, vendor, req)
	})
	r.record(req.Channel, candidates, outcome)
	return outcome, err
}

func (r *Router) record(channelCode string, candidates []string, out Outcome) {
	if r.metrics == nil {
		return
	}
	ch := strings.ToUpper(strings.TrimSpace(channelCode))
	for i, a := range out.Attempts {
		outcome := "ok"
		switch {
		case a.Skipped:
			outcome = "skipped"
		case a.Err != nil:
			outcome = "error"
		}
		r.metrics.ChannelDispatchTotal.WithLabelValues(ch, a.Vendor, outcome).Inc()
		if outcome != "ok" && i < len(out.Attempts)-1 {
			r.metrics.ChannelFailoverTotal.WithLabelValues(ch, a.Vendor).Inc()
		}
	}
	for _, v := range candidates {
		val := 0.0
		if r.health.Healthy(v) {
			val = 1
		}
		r.metrics.VendorHealthy.WithLabelValues(v).Set(val)
	}
}

func (r *Router) refreshIfNeeded(ctx context.Context) {
	r.mu.RLock()
	fresh := r.loaded && !r.stale && r.now().Sub(r.loadedAt) < r.ttl
	r.mu.RUnlock()
	if fresh {
		return
	}
	// Only one reload at a time. Others wait here and reuse the result.
	r.loadMu.Lock()
	defer r.loadMu.Unlock()
	r.mu.RLock()
	fresh = r.loaded && !r.stale && r.now().Sub(r.loadedAt) < r.ttl
	r.mu.RUnlock()
	if fresh {
		return
	}
	channels, err := r.store.ListChannels(ctx)
	if err != nil {
		// Keep serving the last good configuration. If there is none, the
		// legacy routing applies. A reload is retried on the next payment.
		return
	}
	routes := buildRoutes(channels, r.exec.IsRegistered)
	codes := make(map[string]bool, len(channels))
	for _, ch := range channels {
		codes[strings.ToUpper(ch.Code)] = true
	}
	r.mu.Lock()
	r.routes = routes
	r.codes = codes
	r.loadedAt = r.now()
	r.loaded = true
	r.stale = false
	r.mu.Unlock()
}

// buildRoutes keeps enabled channels with at least one enabled, registered
// vendor, ordered by priority. Channels with invalid config are dropped here,
// so a bad row cannot break payments.
func buildRoutes(channels []domain.Channel, registered func(string) bool) map[string][]string {
	routes := make(map[string][]string, len(channels))
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		vendors := orderByPriority(ch.Vendors)
		list := make([]string, 0, len(vendors))
		for _, cv := range vendors {
			if !cv.Enabled || !registered(cv.VendorCode) {
				continue
			}
			list = append(list, strings.ToUpper(cv.VendorCode))
		}
		if len(list) > 0 {
			routes[strings.ToUpper(ch.Code)] = list
		}
	}
	return routes
}

// orderByPriority returns a copy sorted by ascending priority (stable insertion sort; lists are short).
func orderByPriority(in []domain.ChannelVendor) []domain.ChannelVendor {
	out := make([]domain.ChannelVendor, len(in))
	copy(out, in)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Priority < out[j-1].Priority; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
