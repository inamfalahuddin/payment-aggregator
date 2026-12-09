//go:build integration

package integration_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/google/uuid"
)

// TestVendorCallbackLog checks that every callback is kept in logs_callback, accepted or
// rejected, with the raw request and the response that was sent back.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000011 applied.
func TestVendorCallbackLog(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repo := postgres.NewVendorCallLogRepository(pool)
	if err := repo.EnsureSchema(ctx, "XENDIT"); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	ref := "cb-" + uuid.NewString()
	accepted := domain.VendorCallbackLog{
		VendorRefID:     ref,
		EventStatus:     "SUCCESS",
		Accepted:        true,
		HTTPStatus:      200,
		RequestMethod:   "POST",
		RequestURL:      "https://gw.example/v1/xendit/webhook",
		RequestHeaders:  []domain.HeaderPair{{Name: "X-Callback-Token", Value: "[REDACTED]"}},
		RequestBody:     []byte(`{"id":"` + ref + `","status":"PAID"}`),
		ResponseHeaders: []domain.HeaderPair{{Name: "Content-Type", Value: "application/json"}},
		ResponseBody:    []byte(`{"status":"accepted"}`),
		CurlCommand:     "curl -sS -X POST 'https://gw.example/v1/xendit/webhook'",
		CreatedAt:       time.Now().UTC(),
	}
	if err := repo.LogVendorCallback(ctx, "XENDIT", accepted); err != nil {
		t.Fatalf("log accepted callback: %v", err)
	}

	t.Run("accepted callback is stored with its response", func(t *testing.T) {
		var accepted bool
		var status int
		var eventStatus, reqHeaders, respBody string
		if err := pool.QueryRow(ctx, `SELECT accepted, http_status, event_status, request_headers::text, convert_from(response_body, 'UTF8')
			FROM vendor_xendit.logs_callback WHERE vendor_ref_id = $1`, ref).
			Scan(&accepted, &status, &eventStatus, &reqHeaders, &respBody); err != nil {
			t.Fatal(err)
		}
		if !accepted || status != 200 || eventStatus != "SUCCESS" {
			t.Fatalf("accepted=%v http=%d event=%s", accepted, status, eventStatus)
		}
		if !strings.Contains(reqHeaders, `"value": "[REDACTED]"`) {
			t.Fatalf("secret header not redacted: %s", reqHeaders)
		}
		if respBody != `{"status":"accepted"}` {
			t.Fatalf("response body = %q", respBody)
		}
	})

	t.Run("a rejected callback with a non-JSON body is kept", func(t *testing.T) {
		rejectedRef := "cb-bad-" + uuid.NewString()
		err := repo.LogVendorCallback(ctx, "XENDIT", domain.VendorCallbackLog{
			VendorRefID:  rejectedRef,
			Accepted:     false,
			HTTPStatus:   401,
			ErrorCode:    "UNAUTHORIZED",
			ErrorMessage: "invalid callback token",
			RequestBody:  []byte("not json at all"),
			CreatedAt:    time.Now().UTC(),
		})
		if err != nil {
			t.Fatalf("log rejected callback: %v", err)
		}
		var accepted bool
		var code, body string
		if err := pool.QueryRow(ctx, `SELECT accepted, error_code, convert_from(request_body, 'UTF8')
			FROM vendor_xendit.logs_callback WHERE vendor_ref_id = $1`, rejectedRef).
			Scan(&accepted, &code, &body); err != nil {
			t.Fatal(err)
		}
		if accepted || code != "UNAUTHORIZED" || body != "not json at all" {
			t.Fatalf("accepted=%v code=%s body=%q", accepted, code, body)
		}
	})

	t.Run("the same callback sent twice is stored twice", func(t *testing.T) {
		if err := repo.LogVendorCallback(ctx, "XENDIT", accepted); err != nil {
			t.Fatalf("log duplicate: %v", err)
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM vendor_xendit.logs_callback WHERE vendor_ref_id = $1`, ref).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 2 {
			t.Fatalf("rows for duplicate callback = %d, want 2", n)
		}
	})
}
