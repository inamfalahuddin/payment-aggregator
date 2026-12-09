//go:build e2e

package e2e_test

// Live test per payment method against the running dev stack and the vendor sandboxes.
// Each case creates its own channel and merchant, creates one payment through the API,
// then checks the transaction row, the stored payment method, and the vendor call log.
//
// Which methods run is chosen with E2E_VENDORS (comma-separated, default "doku"). A method
// whose vendor is not listed is skipped. The vendor must also be enabled on the stack
// (VENDORS_ENABLED) and have credentials, or the create call fails and the case fails.
//
// Run from the repo root with the stack up (make up-dev):
//   E2E_VENDORS=doku,xendit,manjo go test -tags e2e -v -count=1 ./test/e2e/ -run TestPaymentMethods

import (
	"context"
	"encoding/hex"
	"encoding/json"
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

type methodCase struct {
	vendor      string   // vendor code as stored in channel_vendors
	label       string   // test name
	wantMethods []string // accepted payment_method values
	// channel, when set, is an existing channel code to pay through. Some vendors
	// (Manjo, Midtrans) accept only the QRIS channel code, so the test must use it.
	// The test does not change that channel's routing.
	channel string
}

// For each method, the stored instrument must be:
//   CHECKOUT_LINK: a hosted https link in payment_url, payment_code empty
//   VIRTUAL_ACCOUNT, QRIS: the raw instrument in payment_code
var methodCases = []methodCase{
	{vendor: "DOKU", label: "DOKU Checkout link", wantMethods: []string{"CHECKOUT_LINK"}},
	{vendor: "XENDIT", label: "Xendit invoice or virtual account", wantMethods: []string{"VIRTUAL_ACCOUNT", "CHECKOUT_LINK"}},
	{vendor: "MANJO", label: "Manjo QRIS", wantMethods: []string{"QRIS"}, channel: "QRIS"},
	{vendor: "DOKU_QRIS", label: "DOKU SNAP QRIS", wantMethods: []string{"QRIS"}, channel: "QRIS"},
}

func TestPaymentMethods(t *testing.T) {
	apiURL := envOr("E2E_API_URL", defaultAPIURL)
	dsn := envOr("E2E_DB_DSN", defaultDSN)
	aesKey, err := hex.DecodeString(envOr("E2E_AES_MASTER_KEY_HEX", defaultAESKey))
	if err != nil {
		t.Fatalf("E2E_AES_MASTER_KEY_HEX: %v", err)
	}

	enabled := enabledVendors()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(pool.Close)

	for _, tc := range methodCases {
		t.Run(tc.label, func(t *testing.T) {
			if !enabled[tc.vendor] {
				t.Skipf("%s not listed in E2E_VENDORS", tc.vendor)
			}
			runMethodCase(t, ctx, pool, apiURL, aesKey, tc)
		})
	}
}

func runMethodCase(t *testing.T, ctx context.Context, pool *pgxpool.Pool, apiURL string, aesKey []byte, tc methodCase) {
	suffix := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	channelCode := "E2E_" + tc.vendor + "_" + strings.ToUpper(suffix)
	merchantID := "mrc-e2e-" + suffix
	apiKey := "key-e2e-" + suffix
	hmacSecret := "e2e-hmac-" + suffix
	orderID := "ord-e2e-" + suffix

	if tc.channel != "" {
		// Existing channel, used as is. It must already route to this vendor.
		channelCode = tc.channel
	} else {
		// Channel that routes only to this vendor.
		resp := doRequest(t, ctx, http.MethodPut, apiURL+"/v1/admin/channels/"+channelCode, map[string]any{
			"name":    "E2E " + tc.label,
			"enabled": true,
			"vendors": []map[string]any{{"vendor_code": tc.vendor, "priority": 1, "enabled": true}},
		}, map[string]string{"X-Admin-Role": "ADMIN"})
		requireStatus(t, resp, http.StatusOK)
	}

	// Merchant with a balance and a network to this channel.
	encSecret, err := security.EncryptAES256GCM(aesKey, []byte(hmacSecret))
	if err != nil {
		t.Fatalf("encrypt hmac secret: %v", err)
	}
	mustExec(t, pool, `INSERT INTO merchants.accounts (id, name, api_key, hmac_secret_enc, status)
		VALUES ($1, $2, $3, $4, 'ACTIVE')`, merchantID, "Merchant E2E "+tc.label, apiKey, encSecret)
	mustExec(t, pool, `INSERT INTO merchants.balances (merchant_id) VALUES ($1)`, merchantID)
	mustExec(t, pool, `INSERT INTO merchants.payment_networks (merchant_id, vendor_code, channel_code)
		VALUES ($1, $2, $3)`, merchantID, tc.vendor, channelCode)

	// Payment through the API, signed with the merchant HMAC secret.
	body, err := json.Marshal(map[string]any{
		"order_id":         orderID,
		"amount":           15000,
		"currency":         "IDR",
		"channel":          channelCode,
		"preferred_vendor": tc.vendor,
		"customer":         map[string]string{"name": "E2E Test", "email": "e2e@example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := uuid.NewString()
	canonical := strings.Join([]string{http.MethodPost, "/v1/payments", ts, nonce, security.SHA256Hex(body)}, ":")
	sig := security.ComputeHMACSHA256Hex([]byte(hmacSecret), []byte(canonical))
	pr := doRawRequest(t, ctx, http.MethodPost, apiURL+"/v1/payments", body, map[string]string{
		"Content-Type":    "application/json",
		"X-API-Key":       apiKey,
		"X-Timestamp":     ts,
		"X-Nonce":         nonce,
		"X-Signature":     sig,
		"Idempotency-Key": "idem-e2e-" + suffix,
	})
	t.Logf("POST /v1/payments -> %d: %s", pr.status, string(pr.body))
	if pr.status < 200 || pr.status > 299 {
		t.Fatalf("payment create failed with status %d", pr.status)
	}

	// Transaction row and the stored instrument.
	var txID, code, method, url, status string
	if err := pool.QueryRow(ctx, `SELECT id::text, COALESCE(payment_code, ''), COALESCE(payment_method, ''),
		COALESCE(payment_url, ''), status
		FROM transaction.inbound WHERE order_id = $1 AND merchant_id = $2`, orderID, merchantID).
		Scan(&txID, &code, &method, &url, &status); err != nil {
		t.Fatalf("transaction row not found: %v", err)
	}
	t.Logf("transaction id=%s status=%s payment_method=%q payment_url=%q payment_code=%q",
		txID, status, method, url, code)

	if !contains(tc.wantMethods, method) {
		t.Errorf("payment_method = %q, want one of %v", method, tc.wantMethods)
	}
	switch method {
	case "CHECKOUT_LINK":
		if !strings.HasPrefix(url, "https://") {
			t.Errorf("payment_url = %q, want an https checkout link", url)
		}
		if code != "" {
			t.Errorf("payment_code = %q, want empty for a checkout link", code)
		}
	case "VIRTUAL_ACCOUNT", "QRIS":
		if code == "" {
			t.Errorf("payment_code is empty, want the raw %s instrument", method)
		}
	}

	// Vendor call log in the vendor's own schema.
	var logStatus string
	var httpStatus int
	schema := "vendor_" + strings.ToLower(tc.vendor)
	if err := pool.QueryRow(ctx, `SELECT status, http_status FROM `+schema+`.logs_transaction
		WHERE transaction_id = $1::uuid ORDER BY id DESC LIMIT 1`, txID).Scan(&logStatus, &httpStatus); err != nil {
		t.Fatalf("no row in %s.logs_transaction for %s: %v", schema, txID, err)
	}
	if logStatus != "SUCCESS" || httpStatus < 200 || httpStatus > 299 {
		t.Errorf("%s.logs_transaction status=%s http_status=%d, want SUCCESS and 2xx", schema, logStatus, httpStatus)
	}

	// The create event is written to the outbox.
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM outbox_events
		WHERE aggregate_id = $1::uuid AND event_type = 'PAYMENT_CREATED'`, txID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("PAYMENT_CREATED outbox events = %d, want 1", n)
	}
}

// enabledVendors reads E2E_VENDORS, default "doku".
func enabledVendors() map[string]bool {
	out := map[string]bool{}
	raw := os.Getenv("E2E_VENDORS")
	if raw == "" {
		raw = "doku"
	}
	for _, v := range strings.Split(raw, ",") {
		if v = strings.ToUpper(strings.TrimSpace(v)); v != "" {
			out[v] = true
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
