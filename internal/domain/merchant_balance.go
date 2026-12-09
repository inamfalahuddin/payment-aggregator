package domain

import "time"

// MerchantBalance is one merchant's balances for the admin dashboard.
// ActiveBalance is the floating balance (money held, not yet payable for settlement).
// SettleBalance is the payable balance that can be settled.
type MerchantBalance struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Status        string    `json:"status"`
	Currency      string    `json:"currency"`
	ActiveBalance int64     `json:"active_balance"`
	SettleBalance int64     `json:"settle_balance"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// MerchantBalanceTotals sums the balances over all merchants, not only the rows returned.
type MerchantBalanceTotals struct {
	ActiveBalance int64 `json:"active_balance"`
	SettleBalance int64 `json:"settle_balance"`
}

// MerchantBalanceReport is the merchants page payload.
type MerchantBalanceReport struct {
	Items  []MerchantBalance     `json:"data"`
	Totals MerchantBalanceTotals `json:"totals"`
}
