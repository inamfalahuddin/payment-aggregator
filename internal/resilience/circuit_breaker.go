package resilience

import (
	"sync/atomic"
	"time"

	"github.com/sony/gobreaker/v2"
)

type CircuitBreaker struct {
	cb         *gobreaker.CircuitBreaker[any]
	forceOpen  atomic.Bool
	vendorCode string
}

func NewCircuitBreaker(vendorCode string, onStateChange func(vendor string, state gobreaker.State)) *CircuitBreaker {
	wrapper := &CircuitBreaker{vendorCode: vendorCode}
	settings := gobreaker.Settings{
		Name:        "vendor-" + vendorCode,
		MaxRequests: 10,
		Interval:    10 * time.Second,
		Timeout:     15 * time.Second,
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			if counts.Requests < 100 {
				return false
			}
			failureRatio := float64(counts.TotalFailures) / float64(counts.Requests)
			return failureRatio >= 0.50
		},
		OnStateChange: func(_ string, _ gobreaker.State, to gobreaker.State) {
			if onStateChange != nil {
				onStateChange(vendorCode, to)
			}
		},
	}
	wrapper.cb = gobreaker.NewCircuitBreaker[any](settings)
	return wrapper
}

func (c *CircuitBreaker) Execute(fn func() error) error {
	if c.forceOpen.Load() {
		return gobreaker.ErrOpenState
	}
	_, err := c.cb.Execute(func() (any, error) {
		return nil, fn()
	})
	return err
}

func (c *CircuitBreaker) SetForceOpen(open bool) {
	c.forceOpen.Store(open)
}

func (c *CircuitBreaker) State() gobreaker.State {
	if c.forceOpen.Load() {
		return gobreaker.StateOpen
	}
	return c.cb.State()
}
