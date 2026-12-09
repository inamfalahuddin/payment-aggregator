package handler

import (
	"context"

	"payment-aggregator/internal/domain"

	"github.com/google/uuid"
)

func (memQueryStore) ListVendorCalls(context.Context, uuid.UUID) ([]domain.VendorCallItem, error) {
	return nil, nil
}
