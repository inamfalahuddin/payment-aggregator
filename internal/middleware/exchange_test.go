package middleware

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/rs/zerolog"
)

type fakeSink struct {
	mu       sync.Mutex
	rows     []domain.HTTPExchange
	failLeft int
}

func (s *fakeSink) InsertExchanges(_ context.Context, rows []domain.HTTPExchange) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failLeft > 0 {
		s.failLeft--
		return errors.New("db down")
	}
	s.rows = append(s.rows, rows...)
	return nil
}

func (s *fakeSink) all() []domain.HTTPExchange {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.HTTPExchange(nil), s.rows...)
}

func newApp(rec *ExchangeRecorder) *fiber.App {
	app := fiber.New()
	app.Use(RequestID())
	app.Use(Exchange(rec))
	return app
}

func TestExchange_StoresRawRequestAndResponse(t *testing.T) {
	sink := &fakeSink{}
	rec := NewExchangeRecorder(sink, zerolog.Nop())
	app := newApp(rec)
	app.Post("/v1/payments", func(c *fiber.Ctx) error {
		return c.Status(202).SendString(`{"status": "accepted"}`)
	})

	body := "{\n  \"order_id\": \"ord-1\",\n  \"amount\": 150000\n}"
	req := httptest.NewRequest("POST", "/v1/payments?dry=1", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", "mrc_secret")
	req.Header.Set("X-Request-ID", "req-test-1")
	if _, err := app.Test(req); err != nil {
		t.Fatal(err)
	}
	rec.Close()

	rows := sink.all()
	if len(rows) != 1 {
		t.Fatalf("want 1 row, got %d", len(rows))
	}
	ex := rows[0]
	if ex.RequestID != "req-test-1" || ex.Method != "POST" || ex.Path != "/v1/payments?dry=1" {
		t.Fatalf("unexpected identity: %+v", ex)
	}
	if string(ex.RequestBody) != body {
		t.Fatalf("request body not stored raw:\nwant %q\ngot  %q", body, ex.RequestBody)
	}
	if ex.StatusCode != 202 || string(ex.ResponseBody) != `{"status": "accepted"}` {
		t.Fatalf("response not stored: status=%d body=%q", ex.StatusCode, ex.ResponseBody)
	}
	if got := headerValue(ex.RequestHeaders, "X-API-Key"); got != "[REDACTED]" {
		t.Fatalf("secret header must be redacted, got %q", got)
	}
	if got := headerValue(ex.RequestHeaders, "Content-Type"); got != "application/json" {
		t.Fatalf("non-secret header must be kept, got %q", got)
	}
}

// TestExchange_PathSurvivesContextReuse sends two requests back to back, so the
// second one reuses the fasthttp buffers of the first. Both stored paths must stay intact.
func TestExchange_PathSurvivesContextReuse(t *testing.T) {
	sink := &fakeSink{}
	rec := NewExchangeRecorder(sink, zerolog.Nop())
	app := newApp(rec)
	app.Get("/v1/first-route-with-long-name", func(c *fiber.Ctx) error { return c.SendStatus(200) })
	app.Get("/x", func(c *fiber.Ctx) error { return c.SendStatus(200) })

	for _, path := range []string{"/v1/first-route-with-long-name?a=1", "/x"} {
		if _, err := app.Test(httptest.NewRequest("GET", path, nil)); err != nil {
			t.Fatal(err)
		}
	}
	rec.Close()

	rows := sink.all()
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d", len(rows))
	}
	if rows[0].Path != "/v1/first-route-with-long-name?a=1" || rows[1].Path != "/x" {
		t.Fatalf("stored paths were overwritten by buffer reuse: %q, %q", rows[0].Path, rows[1].Path)
	}
}

func TestExchange_RecordsErrorResponse(t *testing.T) {
	sink := &fakeSink{}
	rec := NewExchangeRecorder(sink, zerolog.Nop())
	app := newApp(rec)
	app.Get("/v1/fail", func(c *fiber.Ctx) error {
		return fiber.NewError(fiber.StatusBadRequest, "invalid JSON payload")
	})

	resp, err := app.Test(httptest.NewRequest("GET", "/v1/fail", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 400 {
		t.Fatalf("client must still get 400, got %d", resp.StatusCode)
	}
	rec.Close()

	rows := sink.all()
	if len(rows) != 1 || rows[0].StatusCode != 400 {
		t.Fatalf("error response not recorded: %+v", rows)
	}
	if !strings.Contains(string(rows[0].ResponseBody), "invalid JSON payload") {
		t.Fatalf("stored error body must be the real one, got %q", rows[0].ResponseBody)
	}
}

func TestExchange_RecordsPanicAs500(t *testing.T) {
	sink := &fakeSink{}
	rec := NewExchangeRecorder(sink, zerolog.Nop())
	app := fiber.New()
	app.Use(recover.New())
	app.Use(RequestID())
	app.Use(Exchange(rec))
	app.Get("/boom", func(c *fiber.Ctx) error { panic("kaboom") })

	resp, err := app.Test(httptest.NewRequest("GET", "/boom", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 500 {
		t.Fatalf("want 500, got %d", resp.StatusCode)
	}
	rec.Close()
	rows := sink.all()
	if len(rows) != 1 || rows[0].StatusCode != 500 {
		t.Fatalf("panic must still be recorded as 500: %+v", rows)
	}
}

func TestExchange_TruncatesLargeBodies(t *testing.T) {
	sink := &fakeSink{}
	rec := NewExchangeRecorder(sink, zerolog.Nop())
	app := newApp(rec)
	app.Post("/v1/big", func(c *fiber.Ctx) error {
		b, _ := io.ReadAll(strings.NewReader("ok"))
		return c.Send(b)
	})

	big := strings.Repeat("a", maxStoredBodyBytes+10)
	if _, err := app.Test(httptest.NewRequest("POST", "/v1/big", strings.NewReader(big))); err != nil {
		t.Fatal(err)
	}
	rec.Close()
	ex := sink.all()[0]
	if len(ex.RequestBody) != maxStoredBodyBytes || !ex.RequestBodyTruncated {
		t.Fatalf("want capped body flagged truncated, got len=%d truncated=%v", len(ex.RequestBody), ex.RequestBodyTruncated)
	}
}

func TestRecorder_FlushesOnCloseAndRetriesSinkErrors(t *testing.T) {
	sink := &fakeSink{failLeft: 1}
	rec := NewExchangeRecorder(sink, zerolog.Nop())
	for i := 0; i < 3; i++ {
		rec.Record(domain.HTTPExchange{RequestID: "r", CreatedAt: time.Now()})
	}
	rec.Close()
	if n := len(sink.all()); n != 3 {
		t.Fatalf("all rows must be stored after one retry, got %d", n)
	}
}

func headerValue(hs []domain.HeaderPair, name string) string {
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}
