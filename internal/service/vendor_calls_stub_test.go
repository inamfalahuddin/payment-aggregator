package service

import (
	"context"

	"payment-aggregator/internal/domain"

	"github.com/google/uuid"
)

func (f *fakeStore) ListVendorCalls(context.Context, uuid.UUID) ([]domain.VendorCallItem, error) {
	return nil, nil
}
