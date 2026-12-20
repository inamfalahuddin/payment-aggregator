package qris

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"
)

const testSecret = "test-client-secret"

type fakeDOKU struct {
	t         *testing.T
	pub       *rsa.PublicKey
	mu        sync.Mutex
	tokenHits int
	token     string
	// qrStatus is the responseCode returned by qr-mpm-generate.
	qrStatus string
	// rejectToken makes the next QRIS call return 401 once.
	rejectToken bool
	lastBody    []byte
}

func (f *fakeDOKU) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")

	switch r.URL.Path {
	case pathToken:
		f.tokenHits++
		// Verify the RSA signature over clientID|timestamp.
		digest := sha256.Sum256([]byte(r.Header.Get("X-Client-Key") + "|" + r.Header.Get("X-Timestamp")))
		sig, _ := base64.StdEncoding.DecodeString(r.Header.Get("X-Signature"))
		if err := rsa.VerifyPKCS1v15(f.pub, crypto.SHA256, digest[:], sig); err != nil {
			f.t.Errorf("token signature invalid: %v", err)
		}
		f.token = "tok-" + string(rune('a'+f.tokenHits))
		_, _ = w.Write([]byte(`{"responseCode":"2007300","responseMessage":"Successful","accessToken":"` + f.token + `","tokenType":"Bearer","expiresIn":"900"}`))
		return
	}

	// Every other call must carry a valid token and signature.
	if f.rejectToken {
		f.rejectToken = false
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"responseCode":"4010001","responseMessage":"Access Token Invalid"}`))
		return
	}
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if bearer != f.token {
		f.t.Errorf("bearer %q, want current token %q", bearer, f.token)
	}
	ts := r.Header.Get("X-Timestamp")
	want := signQRIS(testSecret, http.MethodPost, r.URL.Path, bearer, body, ts)
	if r.Header.Get("X-Signature") != want {
		f.t.Errorf("X-SIGNATURE mismatch for %s", r.URL.Path)
	}
	f.lastBody = body

	switch r.URL.Path {
	case pathQRGenerate:
		var req struct {
			PartnerReferenceNo string `json:"partnerReferenceNo"`
		}
		_ = json.Unmarshal(body, &req)
		_, _ = w.Write([]byte(`{"responseCode":"` + f.qrStatus + `","responseMessage":"Successful","referenceNo":"DOKU-1","partnerReferenceNo":"` + req.PartnerReferenceNo + `","qrContent":"000201QRIS"}`))
	case pathQRQuery:
		_, _ = w.Write([]byte(`{"responseCode":"2004700","responseMessage":"Successful","latestTransactionStatus":"00"}`))
	case pathQRRefund:
		_, _ = w.Write([]byte(`{"responseCode":"2004800","responseMessage":"Successful"}`))
	default:
		http.NotFound(w, r)
	}
}

func newTestClient(t *testing.T) (*Client, *fakeDOKU, *httptest.Server) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeDOKU{t: t, pub: &key.PublicKey, qrStatus: "2004700"}
	srv := httptest.NewServer(http.HandlerFunc(fake.handle))
	t.Cleanup(srv.Close)
	c := NewClient(Settings{
		BaseURL:      srv.URL,
		ClientID:     "MCH-TEST",
		ClientSecret: testSecret,
		MerchantID:   "MERCH-1",
		TerminalID:   "TERM1",
		PostalCode:   "12345",
		PrivateKey:   key,
		Timeout:      5 * time.Second,
		MaxIdleConns: 1,
	})
	return c, fake, srv
}

func TestCreatePayment_SignsAndReturnsQRContent(t *testing.T) {
	c, _, _ := newTestClient(t)
	resp, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{
		TransactionID: "tx-123", OrderID: "ord-1", Amount: 15000, Currency: "IDR", Channel: "QRIS",
	})
	if err != nil {
		t.Fatalf("create payment: %v", err)
	}
	if resp.VendorRefID != "tx-123" || resp.PaymentCode != "000201QRIS" || resp.Status != domain.StatusPending {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestToken_IsCachedAcrossCalls(t *testing.T) {
	c, fake, _ := newTestClient(t)
	req := domain.VendorCreateRequest{TransactionID: "tx-1", Amount: 1000, Currency: "IDR"}
	for i := 0; i < 3; i++ {
		if _, err := c.CreatePayment(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	if fake.tokenHits != 1 {
		t.Fatalf("token requested %d times, want 1", fake.tokenHits)
	}
}

func TestToken_RejectedCallRetriesWithNewToken(t *testing.T) {
	c, fake, _ := newTestClient(t)
	req := domain.VendorCreateRequest{TransactionID: "tx-2", Amount: 1000, Currency: "IDR"}
	if _, err := c.CreatePayment(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	// The next QRIS call is rejected with 401: the adapter fetches a new token and
	// repeats the call, so the caller sees no error.
	fake.mu.Lock()
	fake.rejectToken = true
	fake.mu.Unlock()
	if err := c.RefundPayment(context.Background(), domain.VendorRefundRequest{VendorPaymentRef: domain.VendorPaymentRef{VendorRefID: "tx-2"}, RefundNo: "refund-1", Amount: 1000, Reason: "test"}); err != nil {
		t.Fatalf("refund with a revoked token: %v", err)
	}
	if fake.tokenHits != 2 {
		t.Fatalf("token requested %d times, want 2", fake.tokenHits)
	}
}

// After a timeout DOKU may hold the payment, so the reference must come back with
// the error: without it the payment can never be reconciled.
func TestCreatePayment_TransientErrorKeepsReference(t *testing.T) {
	c, _, srv := newTestClient(t)
	if _, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{TransactionID: "tx-a", Amount: 1000, Currency: "IDR"}); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	resp, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{TransactionID: "tx-b", Amount: 1000, Currency: "IDR"})
	if !resilience.IsTransient(err) || resp.VendorRefID != "tx-b" {
		t.Fatalf("resp = %+v, err = %v; want reference tx-b with a transient error", resp, err)
	}
}

func TestCreatePayment_RejectedByDOKUIsValidationError(t *testing.T) {
	c, fake, _ := newTestClient(t)
	fake.qrStatus = "4007300" // not 200: treated as a rejection
	_, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{TransactionID: "tx-3", Amount: 1000, Currency: "IDR"})
	if err == nil || !strings.Contains(err.Error(), "4007300") {
		t.Fatalf("want rejection carrying the code, got %v", err)
	}
}

func TestGetPaymentStatus_MapsLatestTransactionStatus(t *testing.T) {
	cases := map[string]domain.TransactionStatus{
		"00": domain.StatusSuccess,
		"03": domain.StatusPending,
		"04": domain.StatusRefunded,
		"05": domain.StatusCancelled,
		"06": domain.StatusFailed,
	}
	for code, want := range cases {
		if got := mapQRStatus(code); got != want {
			t.Errorf("latestTransactionStatus %s -> %s, want %s", code, got, want)
		}
	}
}

func TestRefundPayment_Succeeds(t *testing.T) {
	c, _, _ := newTestClient(t)
	if err := c.RefundPayment(context.Background(), domain.VendorRefundRequest{VendorPaymentRef: domain.VendorPaymentRef{VendorRefID: "tx-9"}, RefundNo: "refund-1", Amount: 5000, Reason: "customer request"}); err != nil {
		t.Fatalf("refund: %v", err)
	}
}

func TestExternalID_IsNumericAndStable(t *testing.T) {
	a, b := externalID("tx-1"), externalID("tx-1")
	if a != b {
		t.Fatal("same seed must give the same external id")
	}
	for _, r := range a {
		if r < '0' || r > '9' {
			t.Fatalf("external id %q is not numeric", a)
		}
	}
}

func TestStringToSign_Format(t *testing.T) {
	body := []byte(`{"a":1}`)
	got := stringToSign("POST", "/p", "tok", body, "2026-12-07T10:00:00+07:00")
	sum := sha256.Sum256(body)
	want := "POST:/p:tok:" + hexOf(sum[:]) + ":2026-12-07T10:00:00+07:00"
	if got != want {
		t.Fatalf("string to sign:\n got %s\nwant %s", got, want)
	}
	mac := hmac.New(sha512.New, []byte(testSecret))
	mac.Write([]byte(want))
	if signQRIS(testSecret, "POST", "/p", "tok", body, "2026-12-07T10:00:00+07:00") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("signQRIS must be HMAC-SHA512 over the string to sign, base64 encoded")
	}
}

func TestSnapTimestamp_IsWIB(t *testing.T) {
	got := snapTimestamp(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if got != "2026-12-07T07:00:00+07:00" {
		t.Fatalf("timestamp = %s", got)
	}
}

func TestParsePrivateKey_PKCS8AndPKCS1(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	pkcs8Der, _ := x509.MarshalPKCS8PrivateKey(key)
	pkcs8 := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8Der})
	for name, data := range map[string][]byte{"pkcs1": pkcs1, "pkcs8": pkcs8} {
		if _, err := parsePrivateKey(data); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := parsePrivateKey([]byte("not pem")); err == nil {
		t.Error("non-PEM input must be rejected")
	}
}

func hexOf(b []byte) string {
	const hexdigits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, v := range b {
		out = append(out, hexdigits[v>>4], hexdigits[v&0x0f])
	}
	return string(out)
}
