//go:build manjo_e2e

package manjo

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/google/uuid"
)

// These tests call the Manjo UAT (SNAP) environment with real credentials, so they
// only compile with -tags=manjo_e2e and read every secret from the environment.
//
//	set -a; . ./.env; set +a
//	go test -tags=manjo_e2e -count=1 -v -run TestE2E ./internal/adapter/provider/manjo/
//
// Required: MANJO_BASE_URL, MANJO_CLIENT_ID, MANJO_CLIENT_SECRET, MANJO_MERCHANT_ID, MANJO_PRIVATE_KEY.

func e2eClient(t *testing.T) *Client {
	t.Helper()
	for _, k := range []string{"MANJO_BASE_URL", "MANJO_CLIENT_ID", "MANJO_CLIENT_SECRET", "MANJO_MERCHANT_ID", "MANJO_PRIVATE_KEY"} {
		if os.Getenv(k) == "" {
			t.Skipf("%s not set; load .env first", k)
		}
	}
	c, err := NewClient(
		os.Getenv("MANJO_BASE_URL"),
		os.Getenv("MANJO_CLIENT_ID"),
		os.Getenv("MANJO_CLIENT_SECRET"),
		os.Getenv("MANJO_MERCHANT_ID"),
		os.Getenv("MANJO_PRIVATE_KEY"),
		15*time.Second,
		10,
	)
	if err != nil {
		t.Fatalf("build client from env: %v", err)
	}
	return c
}

func e2eCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// TestE2E_AccessToken checks the RSA-signed B2B access token request against UAT.
func TestE2E_AccessToken(t *testing.T) {
	c := e2eClient(t)
	token, err := c.accessToken(e2eCtx(t))
	if err != nil {
		t.Fatalf("access token: %v", err)
	}
	if token == "" {
		t.Fatal("empty access token")
	}
}

// TestE2E_CreateQRIS creates a real QRIS charge on UAT with a unique order id and
// checks that the vendor returns a reference and a QR string.
func TestE2E_CreateQRIS(t *testing.T) {
	c := e2eClient(t)
	orderID := "e2e-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]

	res, err := c.CreatePayment(e2eCtx(t), domain.VendorCreateRequest{
		TransactionID: uuid.NewString(),
		OrderID:       orderID,
		Amount:        10000,
		Currency:      "IDR",
		Channel:       "QRIS",
	})
	if err != nil {
		t.Fatalf("create QRIS on UAT: %v", err)
	}
	if res.VendorRefID == "" {
		t.Error("vendor reference (referenceNo) is empty")
	}
	if res.PaymentCode == "" {
		t.Error("QR string (qrContent) is empty")
	}
	if res.Status != domain.StatusPending {
		t.Errorf("want PENDING after create, got %s", res.Status)
	}
	t.Logf("order=%s vendor_ref=%s qr_len=%d", orderID, res.VendorRefID, len(res.PaymentCode))
}
