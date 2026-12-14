//go:build integration

package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// newCallbackMerchant inserts a merchant with the given default webhook_url ("" for none).
// Requires TEST_DATABASE_DSN with migrations 000001 to 000013 applied.
func newCallbackMerchant(t *testing.T, pool *pgxpool.Pool, webhookURL string) string {
	t.Helper()
	id := "mrc-cb-" + uuid.NewString()[:8]
	var webhook any
	if webhookURL != "" {
		webhook = webhookURL
	}
	mustExec(t, pool, `INSERT INTO merchants.accounts (id, name, api_key, hmac_secret_enc, webhook_url, status)
		VALUES ($1, 'callback test', $2, '\x00', $3, 'ACTIVE')`, id, "key-"+uuid.NewString(), webhook)
	return id
}

func insertInbound(t *testing.T, pool *pgxpool.Pool, merchant string, callbackURL string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var cb any
	if callbackURL != "" {
		cb = callbackURL
	}
	mustExec(t, pool, `INSERT INTO transaction.inbound (id, merchant_id, order_id, idempotency_key, vendor_code,
		payment_channel, amount, currency, status, callback_url, created_at, updated_at)
		VALUES ($1, $2, 'ord-cb', $3, 'MANJO', 'QRIS', 150000, 'IDR', 'PENDING', $4, NOW(), NOW())`,
		id, merchant, "idem-"+id.String(), cb)
	return id
}

func countCallbacks(t *testing.T, pool *pgxpool.Pool, direction string, txID uuid.UUID) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM transaction.merchant_callbacks
		WHERE direction = $1 AND transaction_id = $2`, direction, txID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestMerchantCallbackDefaultsAndBackfill covers US1: the callback address is recorded on
// both money tables, defaults from the merchant, and is a snapshot.
func TestMerchantCallbackDefaultsAndBackfill(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const merchantDefault = "https://merchant.example/default-cb"
	merchant := newCallbackMerchant(t, pool, merchantDefault)

	t.Run("inbound without callback_url takes the merchant default", func(t *testing.T) {
		id := insertInbound(t, pool, merchant, "")
		var got string
		if err := pool.QueryRow(ctx, `SELECT callback_url FROM transaction.inbound WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != merchantDefault {
			t.Fatalf("callback_url = %q, want merchant default %q", got, merchantDefault)
		}
	})

	t.Run("inbound with an explicit callback_url keeps it", func(t *testing.T) {
		const explicit = "https://merchant.example/payments-cb"
		id := insertInbound(t, pool, merchant, explicit)
		var got string
		if err := pool.QueryRow(ctx, `SELECT callback_url FROM transaction.inbound WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != explicit {
			t.Fatalf("callback_url = %q, want %q", got, explicit)
		}
	})

	t.Run("outbound takes the merchant default", func(t *testing.T) {
		id := uuid.New()
		mustExec(t, pool, `INSERT INTO transaction.outbound (id, type, merchant_id, vendor_code, period_date,
			gross_amount, fee_amount, net_amount, currency, status)
			VALUES ($1, 'SETTLEMENT', $2, 'MANJO', '2026-12-09', 100000, 700, 99300, 'IDR', 'PENDING')`, id, merchant)
		var got string
		if err := pool.QueryRow(ctx, `SELECT callback_url FROM transaction.outbound WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != merchantDefault {
			t.Fatalf("outbound callback_url = %q, want %q", got, merchantDefault)
		}
	})

	t.Run("snapshot does not change when the merchant default changes", func(t *testing.T) {
		id := insertInbound(t, pool, merchant, "")
		mustExec(t, pool, `UPDATE merchants.accounts SET webhook_url = 'https://merchant.example/new-default' WHERE id = $1`, merchant)
		var got string
		if err := pool.QueryRow(ctx, `SELECT callback_url FROM transaction.inbound WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != merchantDefault {
			t.Fatalf("snapshot changed: callback_url = %q, want %q", got, merchantDefault)
		}
		mustExec(t, pool, `UPDATE merchants.accounts SET webhook_url = $2 WHERE id = $1`, merchant, merchantDefault)
	})

	t.Run("merchant without default leaves callback_url empty", func(t *testing.T) {
		bare := newCallbackMerchant(t, pool, "")
		id := insertInbound(t, pool, bare, "")
		var got *string
		if err := pool.QueryRow(ctx, `SELECT callback_url FROM transaction.inbound WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != nil {
			t.Fatalf("callback_url = %q, want NULL", *got)
		}
	})
}

// TestMerchantCallbackEnqueue covers the enqueue rules and dedup (research.md R2).
func TestMerchantCallbackEnqueue(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	merchant := newCallbackMerchant(t, pool, "https://merchant.example/cb")

	t.Run("a non-final status queues nothing", func(t *testing.T) {
		id := insertInbound(t, pool, merchant, "")
		if n := countCallbacks(t, pool, "INBOUND", id); n != 0 {
			t.Fatalf("PENDING must not queue a callback, got %d", n)
		}
	})

	t.Run("SUCCESS queues one AUTO job with the transaction's callback_url", func(t *testing.T) {
		id := insertInbound(t, pool, merchant, "")
		mustExec(t, pool, `UPDATE transaction.inbound SET status = 'SUCCESS', paid_at = NOW(), updated_at = NOW() WHERE id = $1`, id)
		if n := countCallbacks(t, pool, "INBOUND", id); n != 1 {
			t.Fatalf("want 1 job, got %d", n)
		}
		var state, trigger, eventKey, url string
		var maxAttempts int
		if err := pool.QueryRow(ctx, `SELECT state, trigger, event_key, callback_url, max_attempts
			FROM transaction.merchant_callbacks WHERE transaction_id = $1`, id).
			Scan(&state, &trigger, &eventKey, &url, &maxAttempts); err != nil {
			t.Fatal(err)
		}
		if state != "PENDING" || trigger != "AUTO" || eventKey != "SUCCESS" ||
			url != "https://merchant.example/cb" || maxAttempts != 6 {
			t.Fatalf("job = state %s trigger %s event %s url %s max %d", state, trigger, eventKey, url, maxAttempts)
		}
	})

	t.Run("repeating the same status queues nothing new", func(t *testing.T) {
		id := insertInbound(t, pool, merchant, "")
		mustExec(t, pool, `UPDATE transaction.inbound SET status = 'SUCCESS', updated_at = NOW() WHERE id = $1`, id)
		mustExec(t, pool, `UPDATE transaction.inbound SET status = 'SUCCESS', updated_at = NOW() WHERE id = $1`, id)
		if n := countCallbacks(t, pool, "INBOUND", id); n != 1 {
			t.Fatalf("want 1 job after repeated SUCCESS, got %d", n)
		}
	})

	t.Run("each new partial refund amount is its own event", func(t *testing.T) {
		id := insertInbound(t, pool, merchant, "")
		mustExec(t, pool, `UPDATE transaction.inbound SET status = 'SUCCESS', updated_at = NOW() WHERE id = $1`, id)
		mustExec(t, pool, `UPDATE transaction.inbound SET status = 'PARTIALLY_REFUNDED', refunded_amount = 50000, updated_at = NOW() WHERE id = $1`, id)
		mustExec(t, pool, `UPDATE transaction.inbound SET status = 'PARTIALLY_REFUNDED', refunded_amount = 90000, updated_at = NOW() WHERE id = $1`, id)
		if n := countCallbacks(t, pool, "INBOUND", id); n != 3 {
			t.Fatalf("want SUCCESS + 2 partial refund jobs (3), got %d", n)
		}
	})

	t.Run("no callback_url means nothing is queued", func(t *testing.T) {
		bare := newCallbackMerchant(t, pool, "")
		id := insertInbound(t, pool, bare, "")
		mustExec(t, pool, `UPDATE transaction.inbound SET status = 'SUCCESS', updated_at = NOW() WHERE id = $1`, id)
		if n := countCallbacks(t, pool, "INBOUND", id); n != 0 {
			t.Fatalf("no callback_url must queue nothing, got %d", n)
		}
	})

	t.Run("outbound SUCCESS queues an OUTBOUND job", func(t *testing.T) {
		id := uuid.New()
		mustExec(t, pool, `INSERT INTO transaction.outbound (id, type, merchant_id, vendor_code, period_date,
			gross_amount, fee_amount, net_amount, currency, status)
			VALUES ($1, 'SETTLEMENT', $2, 'MANJO', '2026-12-08', 100000, 700, 99300, 'IDR', 'PENDING')`, id, merchant)
		mustExec(t, pool, `UPDATE transaction.outbound SET status = 'SUCCESS', updated_at = NOW() WHERE id = $1`, id)
		if n := countCallbacks(t, pool, "OUTBOUND", id); n != 1 {
			t.Fatalf("want 1 OUTBOUND job, got %d", n)
		}
	})
}

// TestMerchantCallbackSendingIsExclusive covers the manual Notify guard (FR-010, SC-005).
func TestMerchantCallbackSendingIsExclusive(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	merchant := newCallbackMerchant(t, pool, "https://merchant.example/cb")
	id := insertInbound(t, pool, merchant, "")

	insertSending := `INSERT INTO transaction.merchant_callbacks
		(direction, transaction_id, transaction_created_at, merchant_id, event_key, status_at_event,
		 callback_url, trigger, state, max_attempts, locked_until)
		VALUES ('INBOUND', $1, NOW(), $2, $3, 'SUCCESS', 'https://merchant.example/cb', 'MANUAL', 'SENDING', 1, NOW() + interval '60 seconds')`

	mustExec(t, pool, insertSending, id, merchant, "MANUAL:"+uuid.NewString())

	_, err := pool.Exec(ctx, insertSending, id, merchant, "MANUAL:"+uuid.NewString())
	if err == nil {
		t.Fatal("a second SENDING job for the same transaction must be rejected")
	}
}
