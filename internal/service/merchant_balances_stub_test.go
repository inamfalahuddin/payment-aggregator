package service

import (
	"context"

	"payment-aggregator/internal/domain"
)

func (f *fakeStore) ListMerchantBalances(context.Context) (domain.MerchantBalanceReport, error) {
	return domain.MerchantBalanceReport{}, nil
}
