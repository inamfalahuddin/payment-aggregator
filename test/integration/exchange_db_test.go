//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/middleware"
	"payment-aggregator/internal/repository/postgres"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

// TestExchange_EndToEndRawRoundTrip sends a real HTTP request through the
// exchange middleware, stores it with COPY into http_exchanges, reads it back
// and checks the stored bytes and the generated curl. Requires TEST_DATABASE_DSN
// with migration 000004 applied.
func TestExchange_EndToEndRawRoundTrip(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo := postgres.NewExchangeRepository(pool)

	reqID := "req-it-" + time.Now().Format("150405.000000000")
	rec := middleware.NewExchangeRecorder(repo, zerolog.Nop())
	app := fiber.New()
	app.Use(middleware.RequestID())
	app.Use(middleware.Exchange(rec))
	app.Post("/v1/payments", func(c *fiber.Ctx) error {
		return c.Status(202).JSON(fiber.Map{"status": "accepted"})
	})

	body := "{\n  \"order_id\": \"ord-it\",\n  \"note\": \"it's raw\"\n}"
	req := httptest.NewRequest("POST", "/v1/payments?src=it", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "mrc_should_not_be_stored")
	req.Header.Set("X-Request-ID", reqID)
	if _, err := app.Test(req); err != nil {
		t.Fatal(err)
	}
	// A GET has no request body and an empty response body. Both must store (NULL bytes once broke COPY).
	getID := reqID + "-get"
	app.Get("/readyz", func(c *fiber.Ctx) error { return c.SendStatus(200) })
	getReq := httptest.NewRequest("GET", "/readyz", nil)
	getReq.Header.Set("X-Request-ID", getID)
	if _, err := app.Test(getReq); err != nil {
		t.Fatal(err)
	}
	rec.Close()

	emptyGet, err := repo.GetExchangesByRequestID(context.Background(), getID)
	if err != nil || len(emptyGet) != 1 {
		t.Fatalf("GET without body must be stored, got %d rows (%v)", len(emptyGet), err)
	}

	got, err := repo.GetExchangesByRequestID(context.Background(), reqID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 stored exchange, got %d", len(got))
	}
	ex := got[0]
	if !bytes.Equal(ex.RequestBody, []byte(body)) {
		t.Fatalf("request body changed in storage:\nwant %q\ngot  %q", body, ex.RequestBody)
	}
	if ex.StatusCode != 202 || ex.Path != "/v1/payments?src=it" {
		t.Fatalf("unexpected row: status=%d path=%q", ex.StatusCode, ex.Path)
	}
	for _, h := range ex.RequestHeaders {
		if strings.EqualFold(h.Name, "X-API-Key") && h.Value != "[REDACTED]" {
			t.Fatalf("API key stored unredacted: %q", h.Value)
		}
	}

	curl := ex.CurlCommand("http://localhost:8080")
	// fasthttp canonicalizes header names (X-Api-Key), so compare case-insensitively.
	for _, want := range []string{"-x post 'http://localhost:8080/v1/payments?src=it'", "--data-binary", "x-api-key: <redacted>"} {
		if !strings.Contains(strings.ToLower(curl), want) {
			t.Fatalf("curl missing %q:\n%s", want, curl)
		}
	}
}
