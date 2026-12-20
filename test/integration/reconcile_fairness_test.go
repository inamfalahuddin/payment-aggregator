//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"payment-aggregator/internal/repository/postgres"

	"github.com/google/uuid"
)

// TestListStalePendingReachesEveryRow: old unpaid payments must not keep newer ones
// from being checked, so paging from the last row seen has to reach all of them.
// Requires TEST_DATABASE_DSN with all migrations applied.
func TestListStalePendingReachesEveryRow(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	merchant := "itest-stale-" + uuid.NewString()[:8]
	if _, err := pool.Exec(ctx, `INSERT INTO merchants.accounts (id, name, api_key, hmac_secret_enc, status) VALUES ($1,$1,$1,'\x00','ACTIVE')`, merchant); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM transaction.inbound WHERE merchant_id = $1`, merchant)
	})
	insert := func(order, ref string) string {
		id := uuid.NewString()
		// Same created_at for all rows: the id has to break the tie.
		if _, err := pool.Exec(ctx, `INSERT INTO transaction.inbound
			(id, merchant_id, order_id, idempotency_key, vendor_code, vendor_ref_id, payment_channel, amount, fee_amount, refunded_amount, currency, status, created_at, updated_at)
			VALUES ($1::uuid,$2,$3,$3,'DOKU',$4,'QRIS',1000,0,0,'IDR','PENDING',date_trunc('hour', now()) - INTERVAL '1 hour',now())`, id, merchant, order, ref); err != nil {
			t.Fatal(err)
		}
		return id
	}
	want := map[string]bool{}
	for i := 0; i < 7; i++ {
		want[insert(fmt.Sprintf("o-%d", i), fmt.Sprintf("%s-%d", merchant, i))] = true
	}
	noRef := insert("o-noref", "")

	repo := postgres.NewPaymentRepository(pool, pool)
	var after time.Time
	var afterID uuid.UUID
	for {
		items, err := repo.ListStalePending(ctx, after, afterID, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, tx := range items {
			if tx.ID.String() == noRef {
				t.Error("a row without a vendor reference cannot be looked up and must be skipped")
			}
			delete(want, tx.ID.String())
			after, afterID = tx.CreatedAt, tx.ID
		}
		if len(items) < 3 {
			break
		}
	}
	if len(want) != 0 {
		t.Errorf("%d stale payments were never listed", len(want))
	}
}
