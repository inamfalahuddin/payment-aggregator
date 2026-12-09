//go:build e2e

package e2e_test

// Live test against the running dev stack and DOKU's sandbox. Nothing here is mocked:
// the API is called over HTTP, the API calls DOKU sandbox, and every step is checked
// in the database afterwards. Rows are kept on purpose so they can be inspected.
//
// Run from the repo root with the stack up (make up-dev):
//   go test -tags e2e -v -count=1 ./test/e2e/ -run TestDOKUSandboxFlow
//
// Optional overrides: E2E_API_URL, E2E_DB_DSN, E2E_AES_MASTER_KEY_HEX.

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultAPIURL = "http://localhost:8081"
	// Direct to postgres, not pgbouncer, so the test does not depend on pooler mode.
	defaultDSN    = "postgres://aggregator:aggregator_secret@localhost:5433/payment_aggregator?sslmode=disable"
	defaultAESKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	vendorCode    = "DOKU"
	sandboxHost   = "api-sandbox.doku.com"
)

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func TestDOKUSandboxFlow(t *testing.T) {
	apiURL := envOr("E2E_API_URL", defaultAPIURL)
	dsn := envOr("E2E_DB_DSN", defaultDSN)
	aesKey, err := hex.DecodeString(envOr("E2E_AES_MASTER_KEY_HEX", defaultAESKey))
	if err != nil {
		t.Fatalf("E2E_AES_MASTER_KEY_HEX: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(pool.Close)

	suffix := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	channelCode := "DOKU_E2E_" + strings.ToUpper(suffix)
	merchantID := "mrc-e2e-" + suffix
	apiKey := "key-e2e-" + suffix
	hmacSecret := "e2e-hmac-" + suffix
	orderID := "ord-e2e-" + suffix
	idemKey := "idem-e2e-" + suffix

	// Step 1: create a channel that routes to DOKU through the admin API.
	t.Run("1 channel is created via admin API and routes to DOKU", func(t *testing.T) {
		body := map[string]any{
			"name":    "QRIS via DOKU (e2e sandbox)",
			"enabled": true,
			"vendors": []map[string]any{{"vendor_code": vendorCode, "priority": 1, "enabled": true}},
		}
		resp := doRequest(t, ctx, http.MethodPut, apiURL+"/v1/admin/channels/"+channelCode, body, map[string]string{
			"X-Admin-Role": "ADMIN",
		})
		requireStatus(t, resp, http.StatusOK)

		var enabled bool
		if err := pool.QueryRow(ctx, `SELECT enabled FROM channels WHERE code = $1`, channelCode).Scan(&enabled); err != nil || !enabled {
			t.Fatalf("channels row %s: enabled=%v err=%v", channelCode, enabled, err)
		}
		var rows int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM channel_vendors
			WHERE channel_code = $1 AND vendor_code = $2 AND priority = 1 AND enabled`, channelCode, vendorCode).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 1 {
			t.Fatalf("channel_vendors rows for %s -> %s = %d, want 1", channelCode, vendorCode, rows)
		}
	})

	// Step 2: create the merchant. There is no merchant API yet, so the rows are written
	// directly. The HMAC secret is encrypted the same way the API decrypts it.
	t.Run("2 merchant is created with balance and network", func(t *testing.T) {
		encSecret, err := security.EncryptAES256GCM(aesKey, []byte(hmacSecret))
		if err != nil {
			t.Fatalf("encrypt hmac secret: %v", err)
		}
		mustExec(t, pool, `INSERT INTO merchants.accounts (id, name, api_key, hmac_secret_enc, status)
			VALUES ($1, $2, $3, $4, 'ACTIVE')`, merchantID, "Merchant E2E DOKU sandbox", apiKey, encSecret)
		mustExec(t, pool, `INSERT INTO merchants.balances (merchant_id) VALUES ($1)`, merchantID)
		mustExec(t, pool, `INSERT INTO merchants.payment_networks (merchant_id, vendor_code, channel_code)
			VALUES ($1, $2, $3)`, merchantID, vendorCode, channelCode)

		var status string
		if err := pool.QueryRow(ctx, `SELECT status FROM merchants.accounts WHERE id = $1`, merchantID).Scan(&status); err != nil || status != "ACTIVE" {
			t.Fatalf("merchant %s: status=%s err=%v", merchantID, status, err)
		}
	})

	// Step 3: the merchant creates a payment on that channel, signed with its HMAC secret.
	t.Run("3 merchant creates a payment that reaches DOKU sandbox", func(t *testing.T) {
		body := map[string]any{
			"order_id":         orderID,
			"amount":           15000,
			"currency":         "IDR",
			"channel":          channelCode,
			"preferred_vendor": vendorCode,
			"customer":         map[string]string{"name": "E2E Test", "email": "e2e@example.com"},
		}
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		nonce := uuid.NewString()
		canonical := strings.Join([]string{http.MethodPost, "/v1/payments", ts, nonce, security.SHA256Hex(raw)}, ":")
		sig := security.ComputeHMACSHA256Hex([]byte(hmacSecret), []byte(canonical))

		resp := doRawRequest(t, ctx, http.MethodPost, apiURL+"/v1/payments", raw, map[string]string{
			"Content-Type":    "application/json",
			"X-API-Key":       apiKey,
			"X-Timestamp":     ts,
			"X-Nonce":         nonce,
			"X-Signature":     sig,
			"Idempotency-Key": idemKey,
		})
		t.Logf("POST /v1/payments -> %d: %s", resp.status, string(resp.body))
		if resp.status < 200 || resp.status > 299 {
			t.Fatalf("payment create failed with status %d", resp.status)
		}
	})

	var txID string
	t.Run("3a transaction.inbound row is inserted", func(t *testing.T) {
		var gotMerchant, gotChannel, gotVendor, gotRef, gotStatus string
		var gotAmount int64
		if err := pool.QueryRow(ctx, `SELECT id::text, merchant_id, payment_channel, vendor_code, COALESCE(vendor_ref_id, ''), status, amount
			FROM transaction.inbound WHERE order_id = $1 AND merchant_id = $2`, orderID, merchantID).
			Scan(&txID, &gotMerchant, &gotChannel, &gotVendor, &gotRef, &gotStatus, &gotAmount); err != nil {
			t.Fatalf("transaction row not found: %v", err)
		}
		check := func(field, got, want string) {
			if got != want {
				t.Errorf("%s = %q, want %q", field, got, want)
			}
		}
		check("merchant_id", gotMerchant, merchantID)
		check("payment_channel", gotChannel, channelCode)
		check("vendor_code", gotVendor, vendorCode)
		if gotRef == "" {
			t.Errorf("vendor_ref_id is empty: DOKU did not return a reference")
		}
		if gotAmount != 15000 {
			t.Errorf("amount = %d, want 15000", gotAmount)
		}
		t.Logf("transaction id=%s status=%s vendor_ref_id=%s", txID, gotStatus, gotRef)
	})

	t.Run("3a2 checkout link is stored apart from the payment code", func(t *testing.T) {
		var code, method, url string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(payment_code, ''), COALESCE(payment_method, ''), COALESCE(payment_url, '')
			FROM transaction.inbound WHERE id = $1::uuid`, txID).Scan(&code, &method, &url); err != nil {
			t.Fatal(err)
		}
		t.Logf("payment_method=%s payment_url=%s payment_code=%q", method, url, code)
		// DOKU Checkout v1 returns only a hosted link, so the code stays empty.
		if method != "CHECKOUT_LINK" {
			t.Errorf("payment_method = %q, want CHECKOUT_LINK", method)
		}
		if !strings.HasPrefix(url, "https://") {
			t.Errorf("payment_url = %q, want the checkout link", url)
		}
		if code != "" {
			t.Errorf("payment_code = %q, want empty for a checkout link", code)
		}
	})

	t.Run("3b vendor call is logged in vendor_doku.logs_transaction", func(t *testing.T) {
		var status, url string
		var httpStatus int
		var attempt int
		if err := pool.QueryRow(ctx, `SELECT status, request_url, http_status, attempt
			FROM vendor_doku.logs_transaction WHERE transaction_id = $1::uuid
			ORDER BY id DESC LIMIT 1`, txID).Scan(&status, &url, &httpStatus, &attempt); err != nil {
			t.Fatalf("no row in vendor_doku.logs_transaction for %s: %v", txID, err)
		}
		t.Logf("logs_transaction status=%s http_status=%d attempt=%d url=%s", status, httpStatus, attempt, url)
		if status != "SUCCESS" {
			t.Errorf("logs_transaction.status = %s, want SUCCESS", status)
		}
		if !strings.Contains(url, sandboxHost) {
			t.Errorf("request_url = %s, want host %s", url, sandboxHost)
		}
		if httpStatus < 200 || httpStatus > 299 {
			t.Errorf("http_status = %d, want 2xx", httpStatus)
		}
	})

	t.Run("3c PAYMENT_CREATED outbox event is inserted", func(t *testing.T) {
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM outbox_events
			WHERE aggregate_id = $1::uuid AND event_type = 'PAYMENT_CREATED'`, txID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("PAYMENT_CREATED outbox events = %d, want 1", n)
		}
	})
}

type httpResult struct {
	status int
	body   []byte
}

func doRequest(t *testing.T, ctx context.Context, method, url string, body any, headers map[string]string) httpResult {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return doRawRequest(t, ctx, method, url, raw, withJSON(headers))
}

func withJSON(h map[string]string) map[string]string {
	out := map[string]string{"Content-Type": "application/json"}
	for k, v := range h {
		out[k] = v
	}
	return out
}

func doRawRequest(t *testing.T, ctx context.Context, method, url string, body []byte, headers map[string]string) httpResult {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return httpResult{status: resp.StatusCode, body: b}
}

func requireStatus(t *testing.T, r httpResult, want int) {
	t.Helper()
	if r.status != want {
		t.Fatalf("status = %d, want %d: %s", r.status, want, string(r.body))
	}
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec failed: %v\nsql: %s", err, fmt.Sprint(sql))
	}
}
