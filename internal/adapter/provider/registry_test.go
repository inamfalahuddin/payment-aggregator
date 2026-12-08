package vendor

import (
	"testing"

	"payment-aggregator/internal/observability"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sony/gobreaker/v2"
)

func TestRegistry_IsRegisteredAndCircuitStates(t *testing.T) {
	reg := NewRegistry(observability.NewMetrics(prometheus.NewRegistry()))
	reg.Register(fakeVendor{code: "XENDIT"}, 1)
	reg.Register(fakeVendor{code: "DOKU"}, 1)

	if !reg.IsRegistered(" xendit ") {
		t.Fatal("registered vendor must be found regardless of case or spaces")
	}
	if reg.IsRegistered("MANJO") {
		t.Fatal("unloaded vendor must not be reported as registered")
	}

	states := reg.CircuitStates()
	if states["XENDIT"] != "CLOSED" || states["DOKU"] != "CLOSED" {
		t.Fatalf("new circuits must be CLOSED: %v", states)
	}

	if err := reg.SetCircuitState("DOKU", "FORCE_OPEN"); err != nil {
		t.Fatal(err)
	}
	if got := reg.CircuitStates()["DOKU"]; got != "OPEN" {
		t.Fatalf("forced-open circuit must report OPEN, got %s", got)
	}
}

func TestCircuitStateName(t *testing.T) {
	cases := map[gobreaker.State]string{
		gobreaker.StateClosed:   "CLOSED",
		gobreaker.StateHalfOpen: "HALF_OPEN",
		gobreaker.StateOpen:     "OPEN",
	}
	for state, want := range cases {
		if got := circuitStateName(state); got != want {
			t.Fatalf("circuitStateName(%v) = %s, want %s", state, got, want)
		}
	}
}
