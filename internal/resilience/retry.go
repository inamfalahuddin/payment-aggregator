package resilience

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"time"
)

type TransientError struct {
	Err        error
	StatusCode int
}

func (e *TransientError) Error() string { return e.Err.Error() }
func (e *TransientError) Unwrap() error { return e.Err }

func IsTransient(err error) bool {
	if err == nil {
		return false
	}
	var te *TransientError
	if errors.As(err, &te) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// RetryWithFullJitter retries fn up to maxAttempts on transient errors using Full Jitter backoff.
func RetryWithFullJitter(ctx context.Context, maxAttempts int, base, capDelay time.Duration, fn func() error) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var err error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err = fn()
		if err == nil || !IsTransient(err) || attempt == maxAttempts-1 {
			return err
		}
		exp := base << attempt
		if exp > capDelay || exp <= 0 {
			exp = capDelay
		}
		sleep := time.Duration(rand.Int64N(int64(exp) + 1))
		timer := time.NewTimer(sleep)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return err
}
