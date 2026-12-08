package resilience_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"payment-aggregator/internal/resilience"

	"github.com/stretchr/testify/require"
)

func TestRetryWithFullJitter(t *testing.T) {
	attempts := 0
	err := resilience.RetryWithFullJitter(context.Background(), 3, 5*time.Millisecond, 20*time.Millisecond, func() error {
		attempts++
		if attempts < 3 {
			return &resilience.TransientError{Err: errors.New("timeout"), StatusCode: 503}
		}
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 3, attempts)

	nonTransientAttempts := 0
	err = resilience.RetryWithFullJitter(context.Background(), 3, 5*time.Millisecond, 20*time.Millisecond, func() error {
		nonTransientAttempts++
		return errors.New("400 bad request")
	})
	require.Error(t, err)
	require.Equal(t, 1, nonTransientAttempts)
}
