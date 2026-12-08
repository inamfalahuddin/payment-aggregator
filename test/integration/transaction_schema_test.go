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

// TestTransactionLedger checks that transaction.inbound_entity mirrors every
// payment through its lifecycle, and that a settled row is frozen.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000007 applied.
func TestTransactionLedger(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	suffix := uuid.NewString()[:8]
	merchant := "mrc-ledger-" + suffix
	txID := uuid.New()
	created := time.Date(2026, 12, 6, 17, 30, 0, 0, time.UTC) // 00:30 WIB on 2026-12-07

	mustExec(t, pool, `INSERT INTO transactions (id, merchant_id, order_id, idempotency_key, vendor_code,
		payment_channel, amount, fee_amount, currency, status, created_at, updated_at)
		VALUES ($1, $2, 'ord-l', $3, 'MANJO', 'QRIS', 100000, 700, 'IDR', 'PENDING', $4, $4)`,
		txID, merchant, "idem-"+suffix, created)

	t.Run("pending payment is recorded as not eligible", func(t *testing.T) {
		assertInbound(t, pool, txID, "PENDING", "NOT_ELIGIBLE", 99300, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	})

	mustExec(t, pool, `UPDATE transactions SET status = 'SUCCESS', paid_at = NOW(), updated_at = NOW() WHERE id = $1 AND created_at = $2`, txID, created)

	t.Run("successful payment becomes pending settlement", func(t *testing.T) {
		assertInbound(t, pool, txID, "SUCCESS", "PENDING", 99300, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	})

	outboundID := uuid.New()
	mustExec(t, pool, `INSERT INTO transaction.outbound_entity (id, type, merchant_id, vendor_code, period_date,
		gross_amount, fee_amount, net_amount, currency, status)
		VALUES ($1, 'SETTLEMENT', $2, 'MANJO', '2026-12-07', 100000, 700, 99300, 'IDR', 'PENDING')`,
		outboundID, merchant)
	mustExec(t, pool, `UPDATE transaction.inbound_entity SET outbound_id = $1, status = 'SETTLED' WHERE transaction_id = $2`,
		outboundID, txID)

	mustExec(t, pool, `UPDATE transactions SET status = 'REFUNDED', refunded_amount = 100000, updated_at = NOW()
		WHERE id = $1 AND created_at = $2`, txID, created)

	t.Run("settled row keeps its settlement snapshot after refund", func(t *testing.T) {
		var status string
		var refunded, net int64
		if err := pool.QueryRow(ctx, `SELECT status, refunded_amount, net_amount FROM transaction.inbound_entity WHERE transaction_id = $1`,
			txID).Scan(&status, &refunded, &net); err != nil {
			t.Fatal(err)
		}
		if status != "SETTLED" || refunded != 0 || net != 99300 {
			t.Fatalf("settled row changed: status=%s refunded=%d net=%d", status, refunded, net)
		}
	})

	t.Run("failed payment is recorded as not eligible", func(t *testing.T) {
		failedID := uuid.New()
		mustExec(t, pool, `INSERT INTO transactions (id, merchant_id, order_id, idempotency_key, vendor_code,
			payment_channel, amount, currency, status, created_at, updated_at)
			VALUES ($1, $2, 'ord-f', $3, 'MANJO', 'QRIS', 5000, 'IDR', 'FAILED', NOW(), NOW())`,
			failedID, merchant, "idem-f-"+suffix)
		assertInbound(t, pool, failedID, "FAILED", "NOT_ELIGIBLE", 5000, time.Time{})
	})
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
		FROM xendit.transaction_logs WHERE transaction_id = $1`, txID).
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

// assertInbound checks the mirrored row. A zero settlementDate skips that check.
func assertInbound(t *testing.T, pool *pgxpool.Pool, txID uuid.UUID, txStatus, status string, net int64, settlementDate time.Time) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var gotTx, gotStatus string
	var gotNet int64
	var gotDate time.Time
	if err := pool.QueryRow(ctx, `SELECT transaction_status, status, net_amount, settlement_date
		FROM transaction.inbound_entity WHERE transaction_id = $1`, txID).
		Scan(&gotTx, &gotStatus, &gotNet, &gotDate); err != nil {
		t.Fatalf("inbound row for %s: %v", txID, err)
	}
	if gotTx != txStatus || gotStatus != status || gotNet != net {
		t.Fatalf("inbound: tx=%s status=%s net=%d, want tx=%s status=%s net=%d", gotTx, gotStatus, gotNet, txStatus, status, net)
	}
	if !settlementDate.IsZero() && !gotDate.Equal(settlementDate) {
		t.Fatalf("settlement_date = %s, want %s", gotDate.Format("2006-01-02"), settlementDate.Format("2006-01-02"))
	}
}
