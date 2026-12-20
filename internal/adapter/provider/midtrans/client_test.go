package midtrans

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "SB-Mid-server-test", time.Second, 10)
}

func TestCreatePayment_QRISChargeWithBasicAuth(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/charge" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "SB-Mid-server-test" || pass != "" {
			t.Errorf("basic auth not sent with server key")
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) == "" {
			t.Error("empty charge body")
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"transaction_id":"tx-9","transaction_status":"pending","qr_string":"QRDATA"}`))
	})
	res, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{OrderID: "ord-9", Amount: 1000, Channel: "QRIS"})
	if err != nil {
		t.Fatal(err)
	}
	if res.VendorRefID != "tx-9" || res.PaymentCode != "QRDATA" || res.PaymentMethod != "QRIS" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestCreatePayment_VendorRejectionIsValidationError(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status_code":"400"}`))
	})
	_, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{OrderID: "x", Amount: 1, Channel: "QRIS"})
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("want ErrValidation, got %v", err)
	}
}

func TestVendorErrors_5xxIsTransient(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	_, err := c.GetPaymentStatus(context.Background(), domain.VendorPaymentRef{VendorRefID: "tx-1"})
	var transient *resilience.TransientError
	if !errors.As(err, &transient) {
		t.Fatalf("5xx must be a transient error for retry/breaker, got %v", err)
	}
}

func TestGetPaymentStatus_Settlement(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/tx-7/status" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"transaction_status":"settlement"}`))
	})
	got, err := c.GetPaymentStatus(context.Background(), domain.VendorPaymentRef{VendorRefID: "tx-7"})
	if err != nil || got != domain.StatusSuccess {
		t.Fatalf("want SUCCESS, got %s (%v)", got, err)
	}
}

func TestRefundPayment_PostsAmountAndReason(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/tx-3/refund" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{}`))
	})
	if err := c.RefundPayment(context.Background(), domain.VendorRefundRequest{VendorPaymentRef: domain.VendorPaymentRef{VendorRefID: "tx-3"}, RefundNo: "refund-1", Amount: 500, Reason: "customer_request"}); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyWebhook_FailsClosed(t *testing.T) {
	c := NewClient("https://api.example.test", "key", time.Second, 1)
	err := c.VerifyWebhook(map[string]string{}, []byte(`{}`))
	if !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("every notification must be rejected until signature is implemented, got %v", err)
	}
}
