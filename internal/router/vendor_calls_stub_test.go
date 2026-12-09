package router

import (
	"context"

	"payment-aggregator/internal/domain"

	"github.com/google/uuid"
)

func (stubQueryStore) ListVendorCalls(context.Context, uuid.UUID) ([]domain.VendorCallItem, error) {
	return nil, nil
}
