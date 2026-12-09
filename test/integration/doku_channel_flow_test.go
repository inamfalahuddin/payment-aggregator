//go:build integration

package integration_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	vendor "payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/adapter/provider/doku/snap/qris"
	"payment-aggregator/internal/channel"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/service"

	"github.com/google/uuid"
)

// startFakeDOKUQRIS runs a stand-in for DOKU's SNAP QRIS API. It issues a token and
// answers QR generate with qrContent. The returned func reports the partnerReferenceNo
// of the last QR generate request.
func startFakeDOKUQRIS(t *testing.T, qrContent string) (*httptest.Server, func() string) {
	t.Helper()
	var mu sync.Mutex
	var partnerRef string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/authorization/v1/access-token/b2b":
			_, _ = w.Write([]byte(`{"responseCode":"2007300","responseMessage":"Successful","accessToken":"tok-it","tokenType":"Bearer","expiresIn":"900"}`))
		case "/snap-adapter/b2b/v1.0/qr/qr-mpm-generate":
			var req struct {
				PartnerReferenceNo string `json:"partnerReferenceNo"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			partnerRef = req.PartnerReferenceNo
			mu.Unlock()
			resp, _ := json.Marshal(map[string]string{
				"responseCode":       "2004700",
				"responseMessage":    "Successful",
				"referenceNo":        "DOKU-IT-1",
				"partnerReferenceNo": req.PartnerReferenceNo,
				"qrContent":          qrContent,
			})
			_, _ = w.Write(resp)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() string {
		mu.Lock()
		defer mu.Unlock()
		return partnerRef
	}
}

// TestDOKUChannelTransactionFlow runs the whole incoming path: create a channel that
// routes to DOKU, create a merchant that uses it, then create a QRIS payment as that
// merchant. Each step is checked in the database. The rows are kept on purpose, so
// they can be inspected afterwards.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000011 applied.
func TestDOKUChannelTransactionFlow(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	const vendorCode = "DOKU_QRIS"
	const qrContent = "00020101021226DOKUQRIS-FLOW"
	suffix := uuid.NewString()[:8]
	channelCode := "QRIS_" + strings.ToUpper(suffix)
	merchantID := "mrc-doku-" + suffix
	apiKey := "key-doku-" + suffix

	doku, partnerRefSent := startFakeDOKUQRIS(t, qrContent)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	client := qris.NewClient(qris.Settings{
		BaseURL:      doku.URL,
		ClientID:     "MCH-IT",
		ClientSecret: "it-secret",
		MerchantID:   "MERCH-IT",
		TerminalID:   "TERM-IT",
		PostalCode:   "12345",
		PrivateKey:   key,
		Timeout:      5 * time.Second,
		MaxIdleConns: 1,
	})
	reg := vendor.NewRegistry(nil)
	reg.Register(client, 10)

	// transactions and channel routes reference vendors by foreign key, so the vendor row
	// must exist. It is kept, like the other vendor rows (see SyncVendors).
	mustExec(t, pool, `INSERT INTO vendors (code) VALUES ($1) ON CONFLICT (code) DO NOTHING`, vendorCode)

	chRepo := postgres.NewChannelRepository(pool)
	health := channel.NewHealth(3, 30*time.Second, nil)
	router := channel.NewRouter(chRepo, reg, health, nil, 0)
	admin := channel.NewAdmin(chRepo, reg, router)
	svc := service.NewPaymentService(postgres.NewPaymentRepository(pool, pool), reg, router)

	// Step 1: create the channel through the same admin path the API uses.
	t.Run("1 channel is created and routes to DOKU", func(t *testing.T) {
		saved, err := admin.Save(ctx, domain.Channel{
			Code:    channelCode,
			Name:    "QRIS via DOKU (integration test)",
			Enabled: true,
			Vendors: []domain.ChannelVendor{{VendorCode: vendorCode, Priority: 1, Enabled: true}},
		})
		if err != nil {
			t.Fatalf("create channel: %v", err)
		}
		if saved.Code != channelCode {
			t.Fatalf("channel code = %s, want %s", saved.Code, channelCode)
		}

		var enabled bool
		if err := pool.QueryRow(ctx, `SELECT enabled FROM channels WHERE code = $1`, channelCode).Scan(&enabled); err != nil || !enabled {
			t.Fatalf("channels row for %s: enabled=%v err=%v", channelCode, enabled, err)
		}
		var vendorRows int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM channel_vendors WHERE channel_code = $1 AND vendor_code = $2 AND priority = 1 AND enabled`,
			channelCode, vendorCode).Scan(&vendorRows); err != nil {
			t.Fatal(err)
		}
		if vendorRows != 1 {
			t.Fatalf("channel_vendors rows for %s -> %s = %d, want 1", channelCode, vendorCode, vendorRows)
		}
		if got := router.Candidates(ctx, channelCode, ""); len(got) != 1 || got[0] != vendorCode {
			t.Fatalf("router candidates = %v, want [%s]", got, vendorCode)
		}
	})

	// Step 2: create the merchant. There is no merchant API in the code yet, so the
	// rows are written the way the merchants schema expects them.
	t.Run("2 merchant is created with balance and network", func(t *testing.T) {
		mustExec(t, pool, `INSERT INTO merchants.accounts (id, name, api_key, hmac_secret_enc, status)
			VALUES ($1, $2, $3, $4, 'ACTIVE')`, merchantID, "Merchant DOKU (integration test)", apiKey, []byte("it-hmac-secret"))
		mustExec(t, pool, `INSERT INTO merchants.balances (merchant_id) VALUES ($1) ON CONFLICT (merchant_id) DO NOTHING`, merchantID)
		mustExec(t, pool, `INSERT INTO merchants.payment_networks (merchant_id, vendor_code, channel_code)
			VALUES ($1, $2, $3)`, merchantID, vendorCode, channelCode)

		m, err := postgres.NewPaymentRepository(pool, pool).GetMerchantByAPIKey(ctx, apiKey)
		if err != nil {
			t.Fatalf("merchant cannot authenticate with its API key: %v", err)
		}
		if m.ID != merchantID || m.Status != "ACTIVE" {
			t.Fatalf("merchant = %s %s, want %s ACTIVE", m.ID, m.Status, merchantID)
		}
		var balances int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM merchants.balances WHERE merchant_id = $1`, merchantID).Scan(&balances); err != nil || balances != 1 {
			t.Fatalf("merchants.balances rows = %d (err %v), want 1", balances, err)
		}
	})

	// Step 3: the merchant creates a payment on that channel.
	var txID uuid.UUID
	t.Run("3 merchant transaction is created through DOKU", func(t *testing.T) {
		tx, err := svc.CreatePayment(ctx, service.CreatePaymentInput{
			MerchantID:     merchantID,
			OrderID:        "ord-doku-" + suffix,
			IdempotencyKey: "idem-doku-" + suffix,
			Amount:         15000,
			Currency:       "IDR",
			Channel:        channelCode,
		})
		if err != nil {
			t.Fatalf("create payment: %v", err)
		}
		txID = tx.ID
		if got := partnerRefSent(); got != txID.String() {
			t.Errorf("DOKU partnerReferenceNo = %q, want %q", got, txID)
		}
	})
	if txID == uuid.Nil {
		return
	}

	t.Run("3a transaction row is inserted", func(t *testing.T) {
		var gotMerchant, gotChannel, gotVendor, gotRef, gotStatus, gotPayCode, gotCurrency string
		var gotAmount int64
		if err := pool.QueryRow(ctx, `SELECT merchant_id, payment_channel, vendor_code, COALESCE(vendor_ref_id, ''),
			status, COALESCE(payment_code, ''), amount, currency::text
			FROM transaction.inbound WHERE id = $1`, txID).
			Scan(&gotMerchant, &gotChannel, &gotVendor, &gotRef, &gotStatus, &gotPayCode, &gotAmount, &gotCurrency); err != nil {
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
		check("vendor_ref_id", gotRef, txID.String())
		check("status", gotStatus, string(domain.StatusPending))
		check("payment_code", gotPayCode, qrContent)
		check("currency", gotCurrency, "IDR")
		if gotAmount != 15000 {
			t.Errorf("amount = %d, want 15000", gotAmount)
		}
	})

	t.Run("3b PAYMENT_CREATED outbox event is inserted", func(t *testing.T) {
		var events int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM outbox_events
			WHERE aggregate_id = $1 AND event_type = 'PAYMENT_CREATED' AND aggregate_type = 'PAYMENT' AND status = 'PENDING'`,
			txID).Scan(&events); err != nil {
			t.Fatal(err)
		}
		if events != 1 {
			t.Fatalf("PAYMENT_CREATED outbox events = %d, want 1", events)
		}
	})

	t.Run("3c merchant reads the payment back", func(t *testing.T) {
		got, err := svc.GetPayment(ctx, merchantID, txID)
		if err != nil {
			t.Fatalf("get payment: %v", err)
		}
		if got.VendorCode != vendorCode || got.Channel != channelCode || got.Status != domain.StatusPending {
			t.Fatalf("payment = vendor %s, channel %s, status %s", got.VendorCode, got.Channel, got.Status)
		}
	})
}
