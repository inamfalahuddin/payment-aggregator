package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/security"
)

var testAESKey = func() []byte {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return k
}()

func encryptedSecret(t *testing.T, plain string) []byte {
	t.Helper()
	enc, err := security.EncryptAES256GCM(testAESKey, []byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func inboundTarget(t *testing.T, url string, secret []byte) *domain.CallbackTarget {
	t.Helper()
	return &domain.CallbackTarget{
		Direction:     domain.CallbackInbound,
		TransactionID: "0193b7a0-0000-7000-8000-000000000001",
		MerchantID:    "mrc-1",
		CallbackURL:   url,
		SecretEnc:     secret,
		OrderID:       "ORD-1001",
		Channel:       "QRIS",
		Amount:        150000,
		FeeAmount:     1050,
		Currency:      "IDR",
		Status:        "SUCCESS",
	}
}

func sendingJob(status string) domain.MerchantCallback {
	return domain.MerchantCallback{
		ID:            "0193b7c2-6f3e-7a10-9c1d-2f4e8a1b0c55",
		StatusAtEvent: status,
		Trigger:       domain.CallbackTriggerAuto,
	}
}

// newTestSender uses allowPrivate=true because httptest listens on loopback.
func newTestSender(timeout time.Duration) *CallbackSender {
	return NewCallbackSender(security.NewSSRFSafeClientNoRedirect(timeout, true), testAESKey)
}

func TestSend_SignedRequestVerifies(t *testing.T) {
	const plainSecret = "merchant-cb-secret"
	var gotBody []byte
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		gotHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	}))
	defer srv.Close()

	target := inboundTarget(t, srv.URL, encryptedSecret(t, plainSecret))
	attempt := newTestSender(5*time.Second).Send(context.Background(), sendingJob("SUCCESS"), target)

	if attempt.Error != "" {
		t.Fatalf("want success, got error %q", attempt.Error)
	}
	if attempt.HTTPStatus == nil || *attempt.HTTPStatus != 200 {
		t.Fatalf("want HTTP 200, got %v", attempt.HTTPStatus)
	}
	if gotHeaders.Get("X-Callback-Id") != "0193b7c2-6f3e-7a10-9c1d-2f4e8a1b0c55" {
		t.Fatalf("X-Callback-Id = %q", gotHeaders.Get("X-Callback-Id"))
	}
	ts := gotHeaders.Get("X-Callback-Timestamp")
	if _, err := strconv.ParseInt(ts, 10, 64); err != nil {
		t.Fatalf("X-Callback-Timestamp not unix seconds: %q", ts)
	}
	if !security.VerifyHMACSHA256Hex([]byte(plainSecret), []byte(ts+"."+string(gotBody)), gotHeaders.Get("X-Callback-Signature")) {
		t.Fatal("merchant-side signature check failed")
	}
	if gotHeaders.Get("Content-Type") != "application/json" {
		t.Fatalf("Content-Type = %q", gotHeaders.Get("Content-Type"))
	}
}

func TestSend_PaymentBodyCarriesEventStatusAndCurrentAmounts(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	target := inboundTarget(t, srv.URL, encryptedSecret(t, "s"))
	target.RefundedAmount = 50000
	newTestSender(5*time.Second).Send(context.Background(), sendingJob("PARTIALLY_REFUNDED"), target)

	var payload domain.CallbackPayload
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("body is not valid JSON: %v", err)
	}
	if payload.Type != "PAYMENT" || payload.Data.Status != "PARTIALLY_REFUNDED" {
		t.Fatalf("type/status = %s/%s", payload.Type, payload.Data.Status)
	}
	if payload.Data.RefundedAmount != 50000 || payload.Data.Amount != 150000 {
		t.Fatalf("amounts wrong: %+v", payload.Data)
	}
}

func TestSend_SettlementBodyHasNoAccountNumber(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	target := &domain.CallbackTarget{
		Direction:           domain.CallbackOutbound,
		TransactionID:       "0193b7a0-0000-7000-8000-000000000002",
		CallbackURL:         srv.URL,
		SecretEnc:           encryptedSecret(t, "s"),
		Type:                "SETTLEMENT",
		PeriodDate:          time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
		GrossAmount:         5000000,
		FeeAmount:           35000,
		NetAmount:           4965000,
		Currency:            "IDR",
		DestinationBankCode: "BNI",
		Status:              "SUCCESS",
	}
	newTestSender(5*time.Second).Send(context.Background(), sendingJob("SUCCESS"), target)

	body := string(gotBody)
	if !strings.Contains(body, `"type":"SETTLEMENT"`) || !strings.Contains(body, `"period_date":"2026-12-09"`) {
		t.Fatalf("settlement body wrong: %s", body)
	}
	if strings.Contains(body, "account") {
		t.Fatalf("destination account must never be sent: %s", body)
	}
}

func TestSend_ErrorCodes(t *testing.T) {
	cases := []struct {
		name      string
		handler   http.HandlerFunc
		timeout   time.Duration
		wantError string
		wantCode  int
	}{
		{"500 is a failure", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }, 5 * time.Second, "HTTP_500", 500},
		{"302 is not followed", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
		}, 5 * time.Second, "REDIRECT_NOT_FOLLOWED", 302},
		{"slow merchant times out", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
			w.WriteHeader(200)
		}, 50 * time.Millisecond, "TIMEOUT", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			target := inboundTarget(t, srv.URL, encryptedSecret(t, "s"))
			attempt := newTestSender(tc.timeout).Send(context.Background(), sendingJob("SUCCESS"), target)
			if attempt.Error != tc.wantError {
				t.Fatalf("error = %q, want %q", attempt.Error, tc.wantError)
			}
			if tc.wantCode != 0 && (attempt.HTTPStatus == nil || *attempt.HTTPStatus != tc.wantCode) {
				t.Fatalf("status = %v, want %d", attempt.HTTPStatus, tc.wantCode)
			}
		})
	}
}

func TestSend_PrivateAddressIsBlockedWhenNotAllowed(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()

	// allowPrivate=false: the loopback target must be refused at dial time.
	sender := NewCallbackSender(security.NewSSRFSafeClientNoRedirect(5*time.Second, false), testAESKey)
	attempt := sender.Send(context.Background(), sendingJob("SUCCESS"), inboundTarget(t, srv.URL, encryptedSecret(t, "s")))
	if attempt.Error != "BLOCKED_ADDRESS" {
		t.Fatalf("error = %q, want BLOCKED_ADDRESS", attempt.Error)
	}
	if hits.Load() != 0 {
		t.Fatal("blocked address must not receive a request")
	}
}

func TestSend_NoSigningSecretMeansNoRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()

	attempt := newTestSender(5*time.Second).Send(context.Background(), sendingJob("SUCCESS"), inboundTarget(t, srv.URL, nil))
	if attempt.Error != "NO_SIGNING_SECRET" {
		t.Fatalf("error = %q, want NO_SIGNING_SECRET", attempt.Error)
	}
	if hits.Load() != 0 {
		t.Fatal("a notification without a signing secret must not be sent")
	}
}

func TestNextAttemptAt_FollowsSchedule(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	want := []time.Duration{time.Minute, 10 * time.Minute, time.Hour, 6 * time.Hour, 18 * time.Hour}
	for n, d := range want {
		got, ok := nextAttemptAt(n+1, now)
		if !ok || got.Sub(now) != d {
			t.Fatalf("after attempt %d: got %v ok=%v, want +%v", n+1, got.Sub(now), ok, d)
		}
	}
	if _, ok := nextAttemptAt(domain.CallbackMaxAutoAttempts, now); ok {
		t.Fatal("no retry after the last attempt")
	}
	if _, ok := nextAttemptAt(0, now); ok {
		t.Fatal("no retry before any attempt")
	}
}
