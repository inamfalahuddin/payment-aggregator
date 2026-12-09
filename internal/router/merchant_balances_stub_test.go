package router

import (
	"context"

	"payment-aggregator/internal/domain"
)

func (stubQueryStore) ListMerchantBalances(context.Context) (domain.MerchantBalanceReport, error) {
	return domain.MerchantBalanceReport{}, nil
}
