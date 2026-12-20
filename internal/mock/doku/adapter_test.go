package doku_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/adapter/provider/doku/snap/qris"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/mock/doku"
)

// newAdapter connects the real DOKU_QRIS adapter to a running mock.
func newAdapter(t *testing.T) (*qris.Client, *httptest.Server) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(doku.New(doku.Config{
		ClientID: "MOCK-CLIENT", ClientSecret: "mock-secret", MerchantID: "MOCK-MERCHANT",
		PublicKey: &key.PublicKey, Logf: t.Logf,
	}))
	t.Cleanup(srv.Close)
	return qris.NewClient(qris.Settings{
		BaseURL: srv.URL, ClientID: "MOCK-CLIENT", ClientSecret: "mock-secret",
		MerchantID: "MOCK-MERCHANT", TerminalID: "TERM1", PostalCode: "12345",
		PrivateKey: key, Timeout: 5 * time.Second, MaxIdleConns: 1,
	}), srv
}

func TestAdapter_CreatePayRefund(t *testing.T) {
	c, srv := newAdapter(t)
	ctx := context.Background()
	created, err := c.CreatePayment(ctx, domain.VendorCreateRequest{TransactionID: "TX-1", Amount: 15000, Currency: "IDR"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(created.PaymentCode, "000201") {
		t.Errorf("PaymentCode = %q, want an EMV QR", created.PaymentCode)
	}
	ref := domain.VendorPaymentRef{VendorRefID: created.VendorRefID, ReferenceNo: created.ReferenceNo}
	wantStatus := func(want domain.TransactionStatus) {
		t.Helper()
		if got, err := c.GetPaymentStatus(ctx, ref); err != nil || got != want {
			t.Fatalf("status = %s, %v; want %s", got, err, want)
		}
	}
	wantStatus(domain.StatusPending)

	resp, err := http.Post(srv.URL+"/__mock/qris/TX-1/pay", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	wantStatus(domain.StatusSuccess)

	if err := c.RefundPayment(ctx, domain.VendorRefundRequest{VendorPaymentRef: ref, RefundNo: "refund-1", Amount: 15000, Reason: "test"}); err != nil {
		t.Fatalf("refund: %v", err)
	}
	wantStatus(domain.StatusRefunded)
}

func TestAdapter_Cancel(t *testing.T) {
	c, _ := newAdapter(t)
	ctx := context.Background()
	created, err := c.CreatePayment(ctx, domain.VendorCreateRequest{TransactionID: "TX-1", Amount: 15000, Currency: "IDR"})
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.VendorPaymentRef{VendorRefID: created.VendorRefID, ReferenceNo: created.ReferenceNo}
	for range 2 { // cancelling again is harmless
		if err := c.CancelPayment(ctx, ref); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := c.GetPaymentStatus(ctx, ref); err != nil || got != domain.StatusCancelled {
		t.Fatalf("status = %s, %v; want CANCELLED", got, err)
	}
}
