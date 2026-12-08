package resilience

import (
	"context"
	"errors"
)

var ErrBulkheadFull = errors.New("vendor concurrency bulkhead full")

type Bulkhead struct {
	sem chan struct{}
}

func NewBulkhead(maxConcurrent int) *Bulkhead {
	if maxConcurrent <= 0 {
		maxConcurrent = 100
	}
	return &Bulkhead{sem: make(chan struct{}, maxConcurrent)}
}

func (b *Bulkhead) Acquire(ctx context.Context) error {
	select {
	case b.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	default:
		return ErrBulkheadFull
	}
}

func (b *Bulkhead) Release() {
	select {
	case <-b.sem:
	default:
	}
}
