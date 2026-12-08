package midtrans

import (
	"net/http/httptest"
	"testing"

	vendor "payment-aggregator/internal/adapter/provider"

	"github.com/gofiber/fiber/v2"
)

func TestRoutes_WebhookIsServedAtDocumentedPath(t *testing.T) {
	app := fiber.New()
	called := ""
	routes(app.Group("/v1/midtrans"), vendor.RouteDeps{Webhook: func(code string) fiber.Handler {
		return func(c *fiber.Ctx) error {
			called = code
			return c.SendStatus(200)
		}
	}})
	resp, err := app.Test(httptest.NewRequest("POST", WebhookPath, nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || called != "MIDTRANS" {
		t.Fatalf("WebhookPath %q not served: status=%d vendor=%q", WebhookPath, resp.StatusCode, called)
	}
}
