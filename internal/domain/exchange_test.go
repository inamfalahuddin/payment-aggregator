package domain

import (
	"strings"
	"testing"
	"time"
)

func TestCurlCommand_ReproducesRequest(t *testing.T) {
	ex := HTTPExchange{
		RequestID:     "req-9",
		CorrelationID: "corr-9",
		Method:        "POST",
		Path:          "/v1/payments?dry=1",
		RequestHeaders: []HeaderPair{
			{Name: "Host", Value: "localhost:8080"},
			{Name: "Content-Type", Value: "application/json"},
			{Name: "X-API-Key", Value: "[REDACTED]"},
		},
		RequestBody: []byte(`{"note": "it's fine"}`),
		StatusCode:  202,
		CreatedAt:   time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC),
	}
	out := ex.CurlCommand("http://localhost:8080/")

	for _, want := range []string{
		"curl -sS -i -X POST 'http://localhost:8080/v1/payments?dry=1'",
		"-H 'Content-Type: application/json'",
		"-H 'X-API-Key: <REDACTED>'",
		`--data-binary '{"note": "it'\''s fine"}'`,
		"fill in X-API-Key before sending",
		"expected_status=202",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("curl output missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "-H 'Host:") {
		t.Errorf("Host header must not be replayed:\n%s", out)
	}
}

func TestCurlCommand_WarnsWhenBodyTruncated(t *testing.T) {
	ex := HTTPExchange{Method: "POST", Path: "/x", RequestBodyTruncated: true, CreatedAt: time.Now()}
	if !strings.Contains(ex.CurlCommand("http://h"), "truncated") {
		t.Fatal("truncated request must be flagged in the curl output")
	}
}
