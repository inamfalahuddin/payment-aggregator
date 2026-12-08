package channel

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestHealth_TripsAfterThresholdAndRecoversAfterCooldown(t *testing.T) {
	c := &clock{t: time.Unix(10_000, 0)}
	h := NewHealth(3, 30*time.Second, c.now)
	unavailable := fmt.Errorf("%w: open", domain.ErrVendorUnavailable)

	h.Record("A", unavailable)
	h.Record("A", unavailable)
	if !h.Healthy("A") {
		t.Fatal("two failures must not trip a threshold of three")
	}
	h.Record("A", unavailable)
	if h.Healthy("A") {
		t.Fatal("third consecutive failure must mark A unhealthy")
	}

	c.advance(29 * time.Second)
	if h.Healthy("A") {
		t.Fatal("A must stay skipped during the cooldown")
	}
	c.advance(2 * time.Second)
	if !h.Healthy("A") {
		t.Fatal("A must be retried once the cooldown has passed")
	}

	// A failed probe after cooldown trips again at once: the count was not reset.
	h.Record("A", unavailable)
	if h.Healthy("A") {
		t.Fatal("a failure after cooldown must skip A again")
	}
}

func TestHealth_SuccessResetsFailures(t *testing.T) {
	h := NewHealth(2, time.Minute, nil)
	unavailable := fmt.Errorf("%w: open", domain.ErrVendorUnavailable)
	h.Record("A", unavailable)
	h.Record("A", nil)
	h.Record("A", unavailable)
	if !h.Healthy("A") {
		t.Fatal("a success between failures must reset the count")
	}
}

func TestHealth_IgnoresBusinessRejectionsAndCancellation(t *testing.T) {
	h := NewHealth(1, time.Minute, nil)
	h.Record("A", fmt.Errorf("%w: rejected", domain.ErrValidation))
	h.Record("A", context.Canceled)
	if !h.Healthy("A") {
		t.Fatal("rejections and client cancellations must not count against a vendor")
	}
}

func TestHealth_CountsTransientAndTimeouts(t *testing.T) {
	h := NewHealth(1, time.Minute, nil)
	h.Record("A", &resilience.TransientError{Err: errors.New("reset")})
	if h.Healthy("A") {
		t.Fatal("a transient error must count")
	}
	h2 := NewHealth(1, time.Minute, nil)
	h2.Record("B", context.DeadlineExceeded)
	if h2.Healthy("B") {
		t.Fatal("a deadline timeout must count")
	}
}

func TestHealth_Snapshot(t *testing.T) {
	c := &clock{t: time.Unix(500, 0)}
	h := NewHealth(1, time.Minute, c.now)
	h.Record("B", fmt.Errorf("%w: open", domain.ErrVendorUnavailable))

	got := h.Snapshot([]string{"A", "B"})
	if len(got) != 2 || got[0].Vendor != "A" || got[1].Vendor != "B" {
		t.Fatalf("snapshot must keep the requested order: %+v", got)
	}
	if !got[0].Healthy || got[0].UnhealthyUntil != 0 {
		t.Fatalf("A never failed and must be healthy: %+v", got[0])
	}
	if got[1].Healthy || got[1].UnhealthyUntil != 560 || got[1].LastErrorAt != 500 || got[1].ConsecutiveFailures != 1 {
		t.Fatalf("B must be unhealthy until 560 with last error at 500: %+v", got[1])
	}
}
