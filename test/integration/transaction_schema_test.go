//go:build integration

package integration_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestTransactionLedger checks that transaction.inbound records every payment through
// its lifecycle, and that a settled row keeps the net amount it was settled with.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000011 applied.
func TestTransactionLedger(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	suffix := uuid.NewString()[:8]
	merchant := "mrc-ledger-" + suffix
	txID := uuid.New()
	created := time.Date(2026, 12, 6, 17, 30, 0, 0, time.UTC) // 00:30 WIB on 2026-12-07

	mustExec(t, pool, `INSERT INTO transaction.inbound (id, merchant_id, order_id, idempotency_key, vendor_code,
		payment_channel, amount, fee_amount, currency, status, created_at, updated_at)
		VALUES ($1, $2, 'ord-l', $3, 'MANJO', 'QRIS', 100000, 700, 'IDR', 'PENDING', $4, $4)`,
		txID, merchant, "idem-"+suffix, created)

	t.Run("pending payment is not eligible for settlement", func(t *testing.T) {
		assertInbound(t, pool, txID, "NOT_ELIGIBLE", 99300, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	})

	mustExec(t, pool, `UPDATE transaction.inbound SET status = 'SUCCESS', paid_at = NOW(), updated_at = NOW() WHERE id = $1 AND created_at = $2`, txID, created)

	t.Run("successful payment becomes pending settlement", func(t *testing.T) {
		assertInbound(t, pool, txID, "PENDING", 99300, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	})

	outboundID := uuid.New()
	mustExec(t, pool, `INSERT INTO transaction.outbound (id, type, merchant_id, vendor_code, period_date,
		gross_amount, fee_amount, net_amount, currency, status)
		VALUES ($1, 'SETTLEMENT', $2, 'MANJO', '2026-12-07', 100000, 700, 99300, 'IDR', 'PENDING')`,
		outboundID, merchant)
	mustExec(t, pool, `UPDATE transaction.inbound SET settled_at = NOW(), settled_task_id = 'settle-test', settlement_status = 'SETTLED' WHERE id = $1 AND created_at = $2`,
		txID, created)

	mustExec(t, pool, `UPDATE transaction.inbound SET status = 'REFUNDED', refunded_amount = 100000, updated_at = NOW()
		WHERE id = $1 AND created_at = $2`, txID, created)

	t.Run("settled row keeps its net amount after refund", func(t *testing.T) {
		var settlement string
		var net, refunded int64
		if err := pool.QueryRow(ctx, `SELECT settlement_status, net_amount, refunded_amount FROM transaction.inbound
			WHERE id = $1 AND created_at = $2`, txID, created).Scan(&settlement, &net, &refunded); err != nil {
			t.Fatal(err)
		}
		if settlement != "SETTLED" || net != 99300 {
			t.Fatalf("settled row changed: settlement=%s net=%d", settlement, net)
		}
		// The payment itself does record the refund; only the settled net is frozen.
		if refunded != 100000 {
			t.Fatalf("refunded_amount on the payment = %d, want 100000", refunded)
		}
	})

	t.Run("failed payment is not eligible for settlement", func(t *testing.T) {
		failedID := uuid.New()
		mustExec(t, pool, `INSERT INTO transaction.inbound (id, merchant_id, order_id, idempotency_key, vendor_code,
			payment_channel, amount, currency, status, created_at, updated_at)
			VALUES ($1, $2, 'ord-f', $3, 'MANJO', 'QRIS', 5000, 'IDR', 'FAILED', NOW(), NOW())`,
			failedID, merchant, "idem-f-"+suffix)
		var settlement string
		if err := pool.QueryRow(ctx, `SELECT settlement_status FROM transaction.inbound WHERE id = $1`, failedID).Scan(&settlement); err != nil {
			t.Fatal(err)
		}
		if settlement != "NOT_ELIGIBLE" {
			t.Fatalf("failed payment settlement_status = %s, want NOT_ELIGIBLE", settlement)
		}
	})
}

// TestTransactionSchemaNames checks that the old names are gone: public.transactions
// moved to transaction.inbound, and the mirror table is removed.
func TestTransactionSchemaNames(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var inbound, outbound, oldPublic, mirror *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('transaction.inbound')::text,
		to_regclass('transaction.outbound')::text,
		to_regclass('public.transactions')::text,
		to_regclass('transaction.inbound_entity')::text`).Scan(&inbound, &outbound, &oldPublic, &mirror); err != nil {
		t.Fatal(err)
	}
	if inbound == nil || outbound == nil {
		t.Fatal("transaction.inbound and transaction.outbound must exist")
	}
	if oldPublic != nil {
		t.Fatalf("public.transactions must not exist, found %s", *oldPublic)
	}
	if mirror != nil {
		t.Fatalf("transaction.inbound_entity must not exist, found %s", *mirror)
	}
}

// TestVendorCallLogKeepsRawExchange checks that the vendor log stores the
// request and response bodies and headers, and the one-line curl.
func TestVendorCallLogKeepsRawExchange(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repo := postgres.NewVendorCallLogRepository(pool)
	if err := repo.EnsureSchema(ctx, "XENDIT"); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	// Running it twice must not fail: the schema is prepared on every startup.
	if err := repo.EnsureSchema(ctx, "XENDIT"); err != nil {
		t.Fatalf("ensure schema second run: %v", err)
	}

	txID := uuid.New()
	curl := "curl -sS -X POST 'https://api.xendit.co/v2/invoices' -H 'Authorization: <REDACTED>' --data-binary '{\"amount\":15000}'"
	err := repo.LogVendorCall(ctx, "XENDIT", domain.VendorCallLog{
		TransactionID:   txID,
		OrderID:         "ord-raw",
		Operation:       "CREATE_PAYMENT",
		Attempt:         1,
		Channel:         "QRIS",
		Amount:          15000,
		Currency:        "IDR",
		Status:          domain.VendorCallSuccess,
		VendorRefID:     "inv-1",
		HTTPStatus:      201,
		LatencyMs:       12.5,
		CreatedAt:       time.Now().UTC(),
		RequestMethod:   "POST",
		RequestURL:      "https://api.xendit.co/v2/invoices",
		RequestHeaders:  []domain.HeaderPair{{Name: "Authorization", Value: "[REDACTED]"}, {Name: "Content-Type", Value: "application/json"}},
		RequestBody:     []byte(`{"amount":15000}`),
		ResponseHeaders: []domain.HeaderPair{{Name: "X-Vendor-Trace", Value: "trace-1"}},
		ResponseBody:    []byte(`{"id":"inv-1"}`),
		CurlCommand:     curl,
	})
	if err != nil {
		t.Fatalf("log vendor call: %v", err)
	}

	var method, url, reqHeaders, respHeaders, curlStored string
	var reqBody, respBody []byte
	if err := pool.QueryRow(ctx, `SELECT request_method, request_url, request_headers::text, request_body,
		response_headers::text, response_body, curl_command
		FROM vendor_xendit.logs_transaction WHERE transaction_id = $1`, txID).
		Scan(&method, &url, &reqHeaders, &reqBody, &respHeaders, &respBody, &curlStored); err != nil {
		t.Fatal(err)
	}
	if method != "POST" || url != "https://api.xendit.co/v2/invoices" {
		t.Fatalf("request line: %s %s", method, url)
	}
	if !strings.Contains(reqHeaders, `"name": "Authorization", "value": "[REDACTED]"`) {
		t.Fatalf("request headers not stored as JSON: %s", reqHeaders)
	}
	if string(reqBody) != `{"amount":15000}` || string(respBody) != `{"id":"inv-1"}` {
		t.Fatalf("bodies: request=%q response=%q", reqBody, respBody)
	}
	if !strings.Contains(respHeaders, "X-Vendor-Trace") {
		t.Fatalf("response headers not stored: %s", respHeaders)
	}
	if curlStored != curl {
		t.Fatalf("curl not stored verbatim:\n%s", curlStored)
	}
}

func ledgerPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := pool.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql[:min(len(sql), 60)], err)
	}
}

// assertInbound checks the settlement view of one payment. A zero settlementDate skips that check.
func assertInbound(t *testing.T, pool *pgxpool.Pool, txID uuid.UUID, settlementStatus string, net int64, settlementDate time.Time) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var gotStatus string
	var gotNet int64
	var gotDate time.Time
	if err := pool.QueryRow(ctx, `SELECT settlement_status, net_amount, settlement_date
		FROM transaction.inbound WHERE id = $1`, txID).
		Scan(&gotStatus, &gotNet, &gotDate); err != nil {
		t.Fatalf("inbound row for %s: %v", txID, err)
	}
	if gotStatus != settlementStatus || gotNet != net {
		t.Fatalf("inbound: settlement=%s net=%d, want settlement=%s net=%d", gotStatus, gotNet, settlementStatus, net)
	}
	if !settlementDate.IsZero() && !gotDate.Equal(settlementDate) {
		t.Fatalf("settlement_date = %s, want %s", gotDate.Format("2006-01-02"), settlementDate.Format("2006-01-02"))
	}
}
