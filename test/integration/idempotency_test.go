//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/middleware"
	"payment-aggregator/internal/repository/postgres"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// idemApp runs handler behind the idempotency middleware, backed by the real database.
func idemApp(t *testing.T, handler fiber.Handler) func(path, key, body string) (int, string) {
	t.Helper()
	cfg := ledgerPool(t).Config()
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol // as in postgres.NewPools
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo := postgres.NewIdempotencyRepository(pool)
	merchant := "itest-" + uuid.NewString()[:8]
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals(middleware.LocalAuthContext, domain.AuthContext{MerchantID: merchant})
		return c.Next()
	})
	app.Post("/*", middleware.Idempotency(nil, repo, time.Hour), handler)
	return func(path, key, body string) (int, string) {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Idempotency-Key", key)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
}

// Cancelling B with the key of "cancel A" must not answer with A's result.
func TestIdempotency_KeyIsBoundToTheEndpoint(t *testing.T) {
	post := idemApp(t, func(c *fiber.Ctx) error { return c.JSON(c.Path()) })
	key := uuid.NewString()
	if st, body := post("/v1/payments/a/cancel", key, ""); st != 200 || body != `"/v1/payments/a/cancel"` {
		t.Fatal(st, body)
	}
	if st, body := post("/v1/payments/b/cancel", key, ""); st != 422 {
		t.Errorf("same key on another payment: %d %s, want 422", st, body)
	}
	if st, body := post("/v1/payments/a/cancel", key, ""); st != 200 || body != `"/v1/payments/a/cancel"` {
		t.Errorf("replay: %d %s", st, body)
	}
}

// A 409 describes the moment, for example "another refund is being processed", and nothing
// was done. The same key must work once that has passed. Other answers are kept.
func TestIdempotency_ConflictIsNotRemembered(t *testing.T) {
	for _, tc := range []struct{ first, want int }{{409, 200}, {400, 400}} {
		t.Run(fmt.Sprint(tc.first), func(t *testing.T) {
			status := tc.first
			post := idemApp(t, func(c *fiber.Ctx) error { return c.Status(status).JSON("answer") })
			key := uuid.NewString()
			post("/x", key, "{}")
			status = 200
			if st, _ := post("/x", key, "{}"); st != tc.want {
				t.Errorf("second answer = %d, want %d", st, tc.want)
			}
		})
	}
}
