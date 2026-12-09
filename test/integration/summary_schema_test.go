//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/google/uuid"
)

// TestMerchantBalanceLedger checks that a credit or debit updates the balance and writes
// one ledger row with the balance after the entry, and that a balance never goes negative.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000011 applied.
func TestMerchantBalanceLedger(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	merchant := "mrc-bal-" + uuid.NewString()[:8]
	mustExec(t, pool, `INSERT INTO merchants.accounts (id, name, api_key, hmac_secret_enc, status)
		VALUES ($1, 'Balance Test', $2, '\x00', 'ACTIVE')`, merchant, "key-"+merchant)
	mustExec(t, pool, `INSERT INTO merchants.balances (merchant_id) VALUES ($1)`, merchant)

	summary := postgres.NewSummaryRepository(pool)

	credit := domain.BalanceEntry{MerchantID: merchant, Direction: domain.DirectionCredit, Bucket: domain.BucketActive,
		Amount: 1000, ReferenceType: "PAYMENT", ReferenceID: "tx-1", Description: "payment"}
	after, err := summary.PostBalanceEntry(ctx, credit)
	if err != nil {
		t.Fatalf("credit: %v", err)
	}
	if after != 1000 {
		t.Fatalf("balance after credit = %d, want 1000", after)
	}

	debit := domain.BalanceEntry{MerchantID: merchant, Direction: domain.DirectionDebit, Bucket: domain.BucketActive,
		Amount: 400, ReferenceType: "DISBURSE", ReferenceID: "out-1", Description: "disbursement"}
	after, err = summary.PostBalanceEntry(ctx, debit)
	if err != nil {
		t.Fatalf("debit: %v", err)
	}
	if after != 600 {
		t.Fatalf("balance after debit = %d, want 600", after)
	}

	t.Run("overdraft is refused and leaves the balance unchanged", func(t *testing.T) {
		big := debit
		big.Amount = 1000
		_, err := summary.PostBalanceEntry(ctx, big)
		if !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("overdraft error = %v, want ErrValidation", err)
		}
		var active int64
		if err := pool.QueryRow(ctx, `SELECT active_balance FROM merchants.balances WHERE merchant_id = $1`, merchant).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if active != 600 {
			t.Fatalf("active_balance = %d after refused debit, want 600", active)
		}
	})

	t.Run("each entry writes one ledger row with the balance after it", func(t *testing.T) {
		rows, err := pool.Query(ctx, `SELECT direction, amount, balance_after FROM summary.balance_ledger
			WHERE merchant_id = $1 ORDER BY id`, merchant)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var dir string
			var amount, after int64
			if err := rows.Scan(&dir, &amount, &after); err != nil {
				t.Fatal(err)
			}
			got = append(got, dir)
			if dir == domain.DirectionDebit && after != 600 {
				t.Fatalf("debit ledger balance_after = %d, want 600", after)
			}
		}
		if len(got) != 2 || got[0] != domain.DirectionCredit || got[1] != domain.DirectionDebit {
			t.Fatalf("ledger directions = %v, want [CREDIT DEBIT]", got)
		}
	})

	t.Run("unknown merchant is not found", func(t *testing.T) {
		_, err := summary.PostBalanceEntry(ctx, domain.BalanceEntry{MerchantID: "no-such-merchant",
			Direction: domain.DirectionCredit, Bucket: domain.BucketActive, Amount: 1})
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("error = %v, want ErrNotFound", err)
		}
	})
}

// TestSettleHistory checks that each status change of a settlement is recorded.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000011 applied.
func TestSettleHistory(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	merchant := "mrc-sh-" + uuid.NewString()[:8]
	outboundID := uuid.New()
	mustExec(t, pool, `INSERT INTO transaction.outbound (id, type, merchant_id, vendor_code, period_date, status)
		VALUES ($1, 'SETTLEMENT', $2, 'MANJO', '2026-12-07', 'PENDING')`, outboundID, merchant)

	summary := postgres.NewSummaryRepository(pool)
	steps := []domain.SettleHistory{
		{OutboundID: outboundID, FromStatus: "", ToStatus: "PENDING"},
		{OutboundID: outboundID, FromStatus: "PENDING", ToStatus: "PROCESSING", Attempt: 1},
		{OutboundID: outboundID, FromStatus: "PROCESSING", ToStatus: "SUCCESS", Attempt: 1, VendorRefID: "disb-9"},
	}
	for _, s := range steps {
		if err := summary.AppendSettleHistory(ctx, pool, s); err != nil {
			t.Fatalf("append %s: %v", s.ToStatus, err)
		}
	}

	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM summary.settle_histories WHERE outbound_id = $1`,
		outboundID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("history rows = %d, want 3", n)
	}
	var ref string
	if err := pool.QueryRow(ctx, `SELECT vendor_ref_id FROM summary.settle_histories WHERE outbound_id = $1 ORDER BY id DESC LIMIT 1`,
		outboundID).Scan(&ref); err != nil {
		t.Fatal(err)
	}
	if ref != "disb-9" {
		t.Fatalf("last vendor_ref_id = %q, want disb-9", ref)
	}
}
