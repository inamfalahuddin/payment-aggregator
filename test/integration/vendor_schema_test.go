//go:build integration

package integration_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/repository/postgres"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestVendorSchema checks that transactions.vendor_code only accepts vendors in
// the vendors table, and that the startup sync makes configured vendors valid.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000011 applied.
func TestVendorSchema(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var seeded int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM vendors WHERE code IN ('XENDIT','DOKU','MIDTRANS','MANJO')`).Scan(&seeded); err != nil {
		t.Fatal(err)
	}
	if seeded != 4 {
		t.Fatalf("migration must seed the four vendors, found %d", seeded)
	}

	// The API startup sync, given the configured vendor codes.
	if err := postgres.NewVendorRepository(pool).SyncVendors(ctx, []string{"XENDIT", "DOKU", "MIDTRANS", "MANJO"}); err != nil {
		t.Fatalf("sync vendors: %v", err)
	}

	// Disabling: only MANJO is configured, so the others must be disabled.
	repo := postgres.NewVendorRepository(pool)
	if err := repo.SyncVendors(ctx, []string{"MANJO"}); err != nil {
		t.Fatalf("sync only MANJO: %v", err)
	}
	var enabledCodes string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(string_agg(code, ',' ORDER BY code), '') FROM vendors WHERE enabled`).Scan(&enabledCodes); err != nil {
		t.Fatal(err)
	}
	if enabledCodes != "MANJO" {
		t.Fatalf("enabled vendors must match config, got %q", enabledCodes)
	}
	// Restore the full list for the remaining checks.
	if err := repo.SyncVendors(ctx, []string{"XENDIT", "DOKU", "MIDTRANS", "MANJO"}); err != nil {
		t.Fatalf("restore vendors: %v", err)
	}

	t.Run("configured vendor is accepted", func(t *testing.T) {
		insertTransaction(t, pool, "MANJO")
	})
	t.Run("unknown vendor is rejected by foreign key", func(t *testing.T) {
		err := tryInsertTransaction(pool, "NOPE")
		if err == nil || !strings.Contains(err.Error(), "fk_transactions_vendor") {
			t.Fatalf("want foreign key violation, got %v", err)
		}
	})
	t.Run("vendor code must be upper case", func(t *testing.T) {
		if err := tryInsertTransaction(pool, "manjo"); err == nil {
			t.Fatal("lower-case vendor code must be rejected")
		}
	})
}

func insertTransaction(t *testing.T, pool *pgxpool.Pool, vendorCode string) {
	t.Helper()
	if err := tryInsertTransaction(pool, vendorCode); err != nil {
		t.Fatalf("insert with vendor %s: %v", vendorCode, err)
	}
}

func tryInsertTransaction(pool *pgxpool.Pool, vendorCode string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	suffix := time.Now().Format("150405.000000000")
	_, err := pool.Exec(ctx, `
		INSERT INTO transaction.inbound (id, merchant_id, order_id, idempotency_key, vendor_code,
		                          payment_channel, amount, status, created_at, updated_at)
		VALUES (gen_random_uuid(), 'mrc-schema-test', $1, $2, $3, 'QRIS', 1000, 'PENDING', NOW(), NOW())`,
		"ord-"+suffix, "idem-"+suffix, vendorCode)
	return err
}
