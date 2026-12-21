//go:build integration

package integration_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestSuccessfulPaymentCreditsBalanceOnce checks that a payment moving to SUCCESS credits the
// merchant's active balance with amount minus fee, and that a repeated SUCCESS report (for
// example a webhook followed by a reconciliation run) does not credit it again.
// Requires TEST_DATABASE_DSN with all migrations up to 000016 applied.
func TestSuccessfulPaymentCreditsBalanceOnce(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	id := uuid.NewString()[:8]
	merchant := "mrc-cr-" + id
	vendorCode := "V" + strings.ToUpper(id) // vendors.code must be upper case
	vendorRef := "REF-" + id
	mustExec(t, pool, `INSERT INTO merchants.accounts (id, name, api_key, hmac_secret_enc, status)
		VALUES ($1, 'Credit Test', $2, '\x00', 'ACTIVE')`, merchant, "key-"+merchant)
	mustExec(t, pool, `INSERT INTO vendors (code) VALUES ($1)`, vendorCode)
	mustExec(t, pool, `INSERT INTO transaction.inbound (id, merchant_id, order_id, idempotency_key, vendor_code,
		vendor_ref_id, payment_channel, amount, fee_amount, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'QRIS', 50000, 750, 'PENDING', NOW())`,
		uuid.New(), merchant, "ORD-"+id, "idem-"+id, vendorCode, vendorRef)

	repo := postgres.NewPaymentRepository(pool, pool)
	if err := repo.UpdateStatusByVendorRefWithOutbox(ctx, vendorCode, vendorRef, "", domain.StatusSuccess, nil); err != nil {
		t.Fatalf("first SUCCESS update: %v", err)
	}
	if got := activeBalance(t, pool, merchant); got != 49250 {
		t.Fatalf("active balance after success = %d, want 49250 (amount 50000 minus fee 750)", got)
	}

	// The same SUCCESS report again must not credit twice.
	if err := repo.UpdateStatusByVendorRefWithOutbox(ctx, vendorCode, vendorRef, "", domain.StatusSuccess, nil); err != nil {
		t.Fatalf("repeated SUCCESS update: %v", err)
	}
	if got := activeBalance(t, pool, merchant); got != 49250 {
		t.Fatalf("active balance after repeated success = %d, want 49250 (no second credit)", got)
	}

	var rows int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM summary.balance_ledger
		WHERE merchant_id = $1 AND reference_type = 'TRANSACTION'`, merchant).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("ledger rows = %d, want 1", rows)
	}
}

func activeBalance(t *testing.T, pool *pgxpool.Pool, merchant string) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var bal int64
	if err := pool.QueryRow(ctx, `SELECT active_balance FROM merchants.balances WHERE merchant_id = $1`, merchant).Scan(&bal); err != nil {
		t.Fatal(err)
	}
	return bal
}
