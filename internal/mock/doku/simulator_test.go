package doku

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// browser sends a request the way the simulator does: no DOKU headers, and an
// optional Origin. The reply body is kept raw because these routes are not JSON.
func browser(h *harness, method, path, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.srv.ServeHTTP(rec, req)
	return rec
}

// createQR makes one pending QRIS through the same generate call the aggregator uses.
func createQR(t *testing.T, h *harness, partnerRef string) {
	t.Helper()
	body := strings.Replace(generateBody, `"partnerReferenceNo":"TX-1"`, `"partnerReferenceNo":"`+partnerRef+`"`, 1)
	h.post(pathGenerate, body).want(t, "2004700", "Request has been processed successfully")
}

func TestListQRIS(t *testing.T) {
	h := newHarness(t)
	createQR(t, h, "TX-B")
	createQR(t, h, "TX-A")

	rec := browser(h, "GET", "/__mock/qris", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got []transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("list is not a JSON array: %v", err)
	}
	if len(got) != 2 || got[0].PartnerReferenceNo != "TX-A" || got[1].PartnerReferenceNo != "TX-B" {
		t.Fatalf("got %+v, want TX-A then TX-B", got)
	}
	if got[0].Status != statusPending {
		t.Fatalf("status = %q, want %q", got[0].Status, statusPending)
	}
}

func TestListQRIS_MarksExpiredAsCanceled(t *testing.T) {
	h := newHarness(t)
	createQR(t, h, "TX-OLD") // generateBody is valid for PT24H
	h.now = h.now.Add(25 * time.Hour)

	var got []transaction
	if err := json.Unmarshal(browser(h, "GET", "/__mock/qris", "").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != statusCanceled {
		t.Fatalf("got %+v, want one CANCELED transaction", got)
	}
}

func TestQRPNG(t *testing.T) {
	h := newHarness(t)
	createQR(t, h, "TX-PNG")

	rec := browser(h, "GET", "/__mock/qris/TX-PNG/qr.png", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", ct)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("body is not a PNG")
	}
}

func TestQRPNG_UnknownRef(t *testing.T) {
	h := newHarness(t)
	if rec := browser(h, "GET", "/__mock/qris/NOPE/qr.png", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestSimulatorPage(t *testing.T) {
	h := newHarness(t)
	rec := browser(h, "GET", "/__mock/simulator", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("/__mock/qris")) {
		t.Fatal("page does not call the mock list endpoint")
	}
}

func TestPayTwiceReturnsConflict(t *testing.T) {
	h := newHarness(t)
	createQR(t, h, "TX-PAY")

	if rec := browser(h, "POST", "/__mock/qris/TX-PAY/pay", ""); rec.Code != http.StatusOK {
		t.Fatalf("pay status = %d, want 200", rec.Code)
	}
	if rec := browser(h, "POST", "/__mock/qris/TX-PAY/pay", ""); rec.Code != http.StatusConflict {
		t.Fatalf("second pay status = %d, want 409", rec.Code)
	}
}

func TestCORS_OnlyForAllowedOriginsOnMockPaths(t *testing.T) {
	h := newHarness(t)
	h.srv.cfg.CORSOrigins = []string{"http://localhost:8080"}

	allowed := browser(h, "GET", "/__mock/qris", "http://localhost:8080")
	if got := allowed.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:8080" {
		t.Fatalf("allowed origin: ACAO = %q", got)
	}
	if got := allowed.Header().Get("Vary"); !strings.Contains(got, "Origin") {
		t.Fatalf("Vary = %q, want Origin", got)
	}

	other := browser(h, "GET", "/__mock/qris", "https://evil.example")
	if got := other.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("foreign origin got ACAO = %q", got)
	}

	pre := browser(h, "OPTIONS", "/__mock/qris/TX-X/pay", "http://localhost:8080")
	if pre.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", pre.Code)
	}
	if got := pre.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:8080" {
		t.Fatalf("preflight ACAO = %q", got)
	}

	// The DOKU endpoints are not opened to browsers.
	token := browser(h, "POST", pathToken, "http://localhost:8080")
	if got := token.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("DOKU path got ACAO = %q", got)
	}
}
