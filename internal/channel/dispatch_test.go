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

// scripted returns an Executor that answers per vendor and records the call order.
type scripted struct {
	errs  map[string]error
	calls []string
}

func (s *scripted) exec(_ context.Context, vendor string) (domain.VendorCreateResponse, error) {
	s.calls = append(s.calls, vendor)
	if err := s.errs[vendor]; err != nil {
		return domain.VendorCreateResponse{}, err
	}
	return domain.VendorCreateResponse{VendorRefID: "ref-" + vendor, Status: domain.StatusPending}, nil
}

func newHealth() *Health {
	return NewHealth(3, time.Minute, func() time.Time { return time.Unix(1_000, 0) })
}

func TestDispatch_FirstHealthyVendorWins(t *testing.T) {
	s := &scripted{}
	out, err := Dispatch(context.Background(), []string{"A", "B"}, newHealth(), s.exec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Vendor != "A" || out.Response.VendorRefID != "ref-A" {
		t.Fatalf("want vendor A, got %+v", out)
	}
	if len(s.calls) != 1 || s.calls[0] != "A" {
		t.Fatalf("B must not be called when A succeeds, calls=%v", s.calls)
	}
}

func TestDispatch_FailsOverWhenCircuitIsOpen(t *testing.T) {
	s := &scripted{errs: map[string]error{
		"A": fmt.Errorf("%w: circuit open for A", domain.ErrVendorUnavailable),
	}}
	out, err := Dispatch(context.Background(), []string{"A", "B"}, newHealth(), s.exec)
	if err != nil {
		t.Fatalf("expected failover to B, got %v", err)
	}
	if out.Vendor != "B" {
		t.Fatalf("want B, got %s", out.Vendor)
	}
	if len(out.Attempts) != 2 || out.Attempts[0].Err == nil {
		t.Fatalf("attempts must show A failing then B succeeding: %+v", out.Attempts)
	}
}

func TestDispatch_FailsOverOn429And503(t *testing.T) {
	for _, status := range []int{429, 503} {
		s := &scripted{errs: map[string]error{
			"A": &resilience.TransientError{Err: errors.New("busy"), StatusCode: status},
		}}
		out, err := Dispatch(context.Background(), []string{"A", "B"}, newHealth(), s.exec)
		if err != nil || out.Vendor != "B" {
			t.Fatalf("status %d: want failover to B, got vendor=%s err=%v", status, out.Vendor, err)
		}
	}
}

func TestDispatch_DoesNotFailOverOnTimeoutOrServerError(t *testing.T) {
	cases := map[string]error{
		"deadline":  context.DeadlineExceeded,
		"500":       &resilience.TransientError{Err: errors.New("boom"), StatusCode: 500},
		"net-error": &resilience.TransientError{Err: errors.New("reset")},
	}
	for name, cause := range cases {
		s := &scripted{errs: map[string]error{"A": cause}}
		out, err := Dispatch(context.Background(), []string{"A", "B"}, newHealth(), s.exec)
		if !errors.Is(err, cause) && err != cause {
			t.Fatalf("%s: want the vendor error back unchanged, got %v", name, err)
		}
		if out.Vendor != "A" {
			t.Fatalf("%s: vendor A made the ambiguous call, got %s", name, out.Vendor)
		}
		for _, c := range s.calls {
			if c == "B" {
				t.Fatalf("%s: B must not be called after an ambiguous failure of A", name)
			}
		}
	}
}

func TestDispatch_DoesNotFailOverOnBusinessRejection(t *testing.T) {
	rejection := fmt.Errorf("%w: xendit status 400", domain.ErrValidation)
	s := &scripted{errs: map[string]error{"A": rejection}}
	_, err := Dispatch(context.Background(), []string{"A", "B"}, newHealth(), s.exec)
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("want validation error, got %v", err)
	}
	if len(s.calls) != 1 {
		t.Fatalf("B must not be tried for a rejected request, calls=%v", s.calls)
	}
}

func TestDispatch_SkipsUnhealthyVendor(t *testing.T) {
	h := newHealth()
	for i := 0; i < 3; i++ {
		h.Record("A", domain.ErrVendorUnavailable)
	}
	s := &scripted{}
	out, err := Dispatch(context.Background(), []string{"A", "B"}, h, s.exec)
	if err != nil || out.Vendor != "B" {
		t.Fatalf("want B, got vendor=%s err=%v", out.Vendor, err)
	}
	if len(s.calls) != 1 || s.calls[0] != "B" {
		t.Fatalf("unhealthy A must not be called, calls=%v", s.calls)
	}
	if !out.Attempts[0].Skipped || out.Attempts[0].Vendor != "A" {
		t.Fatalf("first attempt should record A as skipped: %+v", out.Attempts)
	}
}

func TestDispatch_AllUnhealthyStillTriesInPriorityOrder(t *testing.T) {
	h := newHealth()
	for _, v := range []string{"A", "B"} {
		for i := 0; i < 3; i++ {
			h.Record(v, domain.ErrVendorUnavailable)
		}
	}
	s := &scripted{}
	out, err := Dispatch(context.Background(), []string{"A", "B"}, h, s.exec)
	if err != nil || out.Vendor != "A" {
		t.Fatalf("with every vendor unhealthy, A should still be tried first: vendor=%s err=%v", out.Vendor, err)
	}
}

func TestDispatch_AllFailoverFailuresReturnUnavailable(t *testing.T) {
	s := &scripted{errs: map[string]error{
		"A": fmt.Errorf("%w: open", domain.ErrVendorUnavailable),
		"B": &resilience.TransientError{Err: errors.New("rate"), StatusCode: 429},
	}}
	_, err := Dispatch(context.Background(), []string{"A", "B"}, newHealth(), s.exec)
	if !errors.Is(err, domain.ErrVendorUnavailable) {
		t.Fatalf("want ErrVendorUnavailable when every vendor failed, got %v", err)
	}
	if resilience.IsTransient(err) {
		t.Fatal("final error must not look ambiguous; no vendor processed the request")
	}
}

func TestDispatch_NoCandidates(t *testing.T) {
	_, err := Dispatch(context.Background(), nil, newHealth(), (&scripted{}).exec)
	if !errors.Is(err, domain.ErrVendorUnavailable) {
		t.Fatalf("want ErrVendorUnavailable with no candidates, got %v", err)
	}
}

func TestDispatch_StopsWhenContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &scripted{}
	_, err := Dispatch(ctx, []string{"A"}, newHealth(), s.exec)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if len(s.calls) != 0 {
		t.Fatalf("no vendor may be called after cancellation, calls=%v", s.calls)
	}
}

func TestDispatch_AmbiguousErrorKeepsVendorReference(t *testing.T) {
	timeout := &resilience.TransientError{Err: errors.New("timeout")}
	out, err := Dispatch(context.Background(), []string{"A"}, newHealth(), func(context.Context, string) (domain.VendorCreateResponse, error) {
		return domain.VendorCreateResponse{VendorRefID: "ref-1"}, timeout
	})
	if !errors.Is(err, timeout) || out.Response.VendorRefID != "ref-1" {
		t.Fatalf("out = %+v, err = %v; want ref-1 kept for reconciliation", out, err)
	}
}
