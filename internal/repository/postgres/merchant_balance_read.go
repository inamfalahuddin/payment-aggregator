package postgres

import (
	"context"

	"payment-aggregator/internal/domain"
)

// merchantBalanceLimit caps the merchants returned. Totals are not limited.
const merchantBalanceLimit = 500

// ListMerchantBalances returns merchants with their balances, largest payable first,
// together with the totals over every merchant.
func (r *AdminQueryRepository) ListMerchantBalances(ctx context.Context) (domain.MerchantBalanceReport, error) {
	const listQ = `
		SELECT a.id, a.name, a.status,
		       COALESCE(b.currency, 'IDR'), COALESCE(b.active_balance, 0), COALESCE(b.settle_balance, 0),
		       COALESCE(b.updated_at, a.created_at)
		FROM merchants.accounts a
		LEFT JOIN merchants.balances b ON b.merchant_id = a.id
		ORDER BY COALESCE(b.settle_balance, 0) DESC, a.id
		LIMIT $1`
	rows, err := r.replica.Query(ctx, listQ, merchantBalanceLimit)
	if err != nil {
		return domain.MerchantBalanceReport{}, err
	}
	defer rows.Close()

	report := domain.MerchantBalanceReport{Items: []domain.MerchantBalance{}}
	for rows.Next() {
		var m domain.MerchantBalance
		if err := rows.Scan(&m.ID, &m.Name, &m.Status, &m.Currency, &m.ActiveBalance, &m.SettleBalance, &m.UpdatedAt); err != nil {
			return domain.MerchantBalanceReport{}, err
		}
		report.Items = append(report.Items, m)
	}
	if err := rows.Err(); err != nil {
		return domain.MerchantBalanceReport{}, err
	}

	const totalsQ = `SELECT COALESCE(SUM(active_balance), 0), COALESCE(SUM(settle_balance), 0) FROM merchants.balances`
	if err := r.replica.QueryRow(ctx, totalsQ).Scan(&report.Totals.ActiveBalance, &report.Totals.SettleBalance); err != nil {
		return domain.MerchantBalanceReport{}, err
	}
	return report, nil
}
