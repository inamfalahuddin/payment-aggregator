package handler

import (
	"context"

	"payment-aggregator/internal/domain"
)

func (memQueryStore) ListMerchantBalances(context.Context) (domain.MerchantBalanceReport, error) {
	return domain.MerchantBalanceReport{}, nil
}
