package vendor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/observability"

	"github.com/prometheus/client_golang/prometheus"
)

// httpVendor calls a real HTTP server through the capture transport, the way the
// vendor adapters do.
type httpVendor struct {
	fakeVendor
	url    string
	client *http.Client
}

func (h *httpVendor) CreatePayment(ctx context.Context, req domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	body, _ := json.Marshal(map[string]any{"external_id": req.TransactionID, "amount": req.Amount})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, strings.NewReader(string(body)))
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.SetBasicAuth("xnd_development_secret", "")
	resp, err := h.client.Do(httpReq)
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	var parsed struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return domain.VendorCreateResponse{}, err
	}
	return domain.VendorCreateResponse{VendorRefID: parsed.ID, Status: domain.StatusPending}, nil
}

func newCaptureServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := io.ReadAll(r.Body)
		if string(got) == "" {
			http.Error(w, "empty body", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Vendor-Trace", "trace-123")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"inv-42","status":"PENDING"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCaptureTransport_RecordsRawExchangeAndKeepsBodies(t *testing.T) {
	srv := newCaptureServer(t)
	rec := &domain.VendorHTTPExchange{}
	client := &http.Client{Transport: CaptureTransport{Base: http.DefaultTransport}}

	req, _ := http.NewRequestWithContext(domain.WithVendorHTTPExchange(context.Background(), rec),
		http.MethodPost, srv.URL+"/v2/invoices", strings.NewReader(`{"amount":15000}`))
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth("xnd_development_secret", "")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	// The adapter still reads the whole response body.
	got, _ := io.ReadAll(resp.Body)
	if string(got) != `{"id":"inv-42","status":"PENDING"}` {
		t.Fatalf("adapter body changed: %s", got)
	}

	if rec.Method != http.MethodPost || rec.URL != srv.URL+"/v2/invoices" {
		t.Fatalf("method/url not captured: %s %s", rec.Method, rec.URL)
	}
	if rec.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.StatusCode)
	}
	if string(rec.RequestBody) != `{"amount":15000}` {
		t.Fatalf("request body = %q", rec.RequestBody)
	}
	if string(rec.ResponseBody) != `{"id":"inv-42","status":"PENDING"}` {
		t.Fatalf("response body = %q", rec.ResponseBody)
	}
	if v := headerValue(rec.RequestHeaders, "Content-Type"); v != "application/json" {
		t.Fatalf("content-type = %q", v)
	}
	if v := headerValue(rec.RequestHeaders, "Authorization"); v != "[REDACTED]" {
		t.Fatalf("authorization must be redacted, got %q", v)
	}
	if v := headerValue(rec.ResponseHeaders, "X-Vendor-Trace"); v != "trace-123" {
		t.Fatalf("response header not captured: %q", v)
	}
}

func TestCaptureTransport_WithoutRecorderPassesThrough(t *testing.T) {
	srv := newCaptureServer(t)
	client := &http.Client{Transport: CaptureTransport{}}
	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{}`))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestRegistry_LogsRawExchangeAndOneLineCurl(t *testing.T) {
	srv := newCaptureServer(t)
	reg := NewRegistry(observability.NewMetrics(prometheus.NewRegistry()))
	logs := &memCallLog{}
	reg.SetCallLogger(logs)

	v := &httpVendor{
		fakeVendor: fakeVendor{code: "XENDIT"},
		url:        srv.URL + "/v2/invoices",
		client:     &http.Client{Transport: CaptureTransport{Base: http.DefaultTransport}},
	}
	reg.Register(v, 10)

	req := callLogTestRequest()
	if _, err := reg.ExecuteCreatePayment(context.Background(), "XENDIT", req); err != nil {
		t.Fatalf("payment: %v", err)
	}

	if len(logs.entries) != 1 {
		t.Fatalf("want 1 log entry, got %d", len(logs.entries))
	}
	e := logs.entries[0]
	if e.RequestMethod != http.MethodPost || e.RequestURL != srv.URL+"/v2/invoices" {
		t.Fatalf("request line not logged: %s %s", e.RequestMethod, e.RequestURL)
	}
	if e.HTTPStatus != http.StatusCreated {
		t.Fatalf("http status = %d", e.HTTPStatus)
	}
	if !strings.Contains(string(e.RequestBody), `"amount":15000`) {
		t.Fatalf("request body not logged: %s", e.RequestBody)
	}
	if !strings.Contains(string(e.ResponseBody), `"id":"inv-42"`) {
		t.Fatalf("response body not logged: %s", e.ResponseBody)
	}

	curl := e.CurlCommand
	if strings.Contains(curl, "\n") {
		t.Fatalf("curl must be one line: %q", curl)
	}
	if strings.Contains(curl, "xnd_development_secret") {
		t.Fatalf("secret leaked into curl: %s", curl)
	}
	for _, want := range []string{
		"curl -sS -X POST '" + srv.URL + "/v2/invoices'",
		"-H 'Authorization: <REDACTED>'",
		`--data-binary '{"amount":15000,"external_id":"` + req.TransactionID + `"}'`,
	} {
		if !strings.Contains(curl, want) {
			t.Fatalf("curl missing %q:\n%s", want, curl)
		}
	}
}

func headerValue(h []domain.HeaderPair, name string) string {
	for _, p := range h {
		if strings.EqualFold(p.Name, name) {
			return p.Value
		}
	}
	return ""
}
