package manjo

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"
)

func testKeyPEM(t *testing.T) (string, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), key
}

// fakeManjo serves the access token and QR generate endpoints and counts token calls.
func fakeManjo(t *testing.T, tokenCalls *int32, check func(r *http.Request, body []byte)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case accessTokenPath:
			atomic.AddInt32(tokenCalls, 1)
			_, _ = w.Write([]byte(`{"accessToken":"tok-1","expiresIn":"900","responseCode":"2007300","responseMessage":"Successful"}`))
		case qrGeneratePath:
			if check != nil {
				check(r, body)
			}
			_, _ = w.Write([]byte(`{"responseCode":"2004700","referenceNo":"REF-1","qrContent":"QRDATA"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestAccessTokenRequest_IsRSASignedOverClientIDAndTimestamp(t *testing.T) {
	keyPEM, key := testKeyPEM(t)
	var gotTS, gotKey, gotSig string
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		gotTS, gotKey, gotSig = r.Header.Get("X-TIMESTAMP"), r.Header.Get("X-CLIENT-KEY"), r.Header.Get("X-SIGNATURE")
		_, _ = w.Write([]byte(`{"accessToken":"t","expiresIn":"900","responseCode":"2007300"}`))
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "client-1", "secret", "M-1", keyPEM, time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.accessToken(context.Background()); err != nil {
		t.Fatal(err)
	}
	sig, _ := hex.DecodeString(gotSig)
	sum := sha256.Sum256([]byte(gotKey + "|" + gotTS))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("access token signature does not verify: %v", err)
	}
}

func TestCreatePayment_SignsBodyAndCachesToken(t *testing.T) {
	keyPEM, _ := testKeyPEM(t)
	var tokenCalls int32
	srv := fakeManjo(t, &tokenCalls, func(r *http.Request, body []byte) {
		if r.Header.Get("Authorization") != "Bearer tok-1" || r.Header.Get("X-PARTNER-ID") != "client-1" {
			t.Errorf("missing bearer or partner header")
		}
		// Recompute the SNAP transaction signature from what was actually sent.
		c := &Client{clientSecret: "secret", clientID: "client-1"}
		want := c.symmetricSignature(http.MethodPost, qrGeneratePath, "tok-1", body, r.Header.Get("X-TIMESTAMP"))
		if r.Header.Get("X-SIGNATURE") != want {
			t.Errorf("transaction signature mismatch")
		}
	})
	defer srv.Close()

	c, err := NewClient(srv.URL, "client-1", "secret", "M-1", keyPEM, time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	req := domain.VendorCreateRequest{OrderID: "ord-1", Amount: 150000, Currency: "IDR", Channel: "QRIS"}
	for i := 0; i < 2; i++ {
		res, err := c.CreatePayment(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if res.VendorRefID != "REF-1" || res.PaymentCode != "QRDATA" || res.PaymentMethod != "QRIS" {
			t.Fatalf("unexpected result: %+v", res)
		}
	}
	if tokenCalls != 1 {
		t.Fatalf("token must be cached: want 1 token call, got %d", tokenCalls)
	}
}

func TestCreatePayment_RejectsNonQRISBeforeAnyCall(t *testing.T) {
	keyPEM, _ := testKeyPEM(t)
	var tokenCalls int32
	srv := fakeManjo(t, &tokenCalls, nil)
	defer srv.Close()
	c, _ := NewClient(srv.URL, "client-1", "secret", "M-1", keyPEM, time.Second, 1)

	_, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{OrderID: "x", Amount: 1, Channel: "VA_BCA"})
	if !errors.Is(err, domain.ErrValidation) || tokenCalls != 0 {
		t.Fatalf("want validation error and no vendor call, got err=%v calls=%d", err, tokenCalls)
	}
}

func TestVendorServerError_IsTransient(t *testing.T) {
	keyPEM, _ := testKeyPEM(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, "client-1", "secret", "M-1", keyPEM, time.Second, 1)

	_, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{OrderID: "x", Amount: 1, Channel: "QRIS"})
	var transient *resilience.TransientError
	if !errors.As(err, &transient) {
		t.Fatalf("5xx must be transient, got %v", err)
	}
}

func TestCancelAndStatus_ReturnExplicitErrors(t *testing.T) {
	keyPEM, _ := testKeyPEM(t)
	c, _ := NewClient("https://api.example.test", "client-1", "secret", "M-1", keyPEM, time.Second, 1)
	if err := c.CancelPayment(context.Background(), domain.VendorPaymentRef{VendorRefID: "REF-1"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("cancel must be an explicit validation error, got %v", err)
	}
	if _, err := c.GetPaymentStatus(context.Background(), domain.VendorPaymentRef{VendorRefID: "REF-1"}); err == nil || !strings.Contains(err.Error(), "not implemented") {
		t.Fatalf("status must be an explicit not-implemented error, got %v", err)
	}
}

func TestVerifyWebhook_FailsClosed(t *testing.T) {
	keyPEM, _ := testKeyPEM(t)
	c, _ := NewClient("https://api.example.test", "client-1", "secret", "M-1", keyPEM, time.Second, 1)
	if err := c.VerifyWebhook(map[string]string{"X-SIGNATURE": "anything"}, []byte(`{}`)); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("every notification must be rejected until verified, got %v", err)
	}
}
