package nonsnap

import (
	"net/http/httptest"
	"testing"
	"time"

	vendor "payment-aggregator/internal/adapter/provider"

	"github.com/gofiber/fiber/v2"
)

func TestRoutes_WebhookIsServedAtSignedPath(t *testing.T) {
	app := fiber.New()
	called := ""
	routes(app.Group("/v1/doku"), vendor.RouteDeps{Webhook: func(code string) fiber.Handler {
		return func(c *fiber.Ctx) error {
			called = code
			return c.SendStatus(200)
		}
	}})

	// The route and the HMAC target must be the same path.
	resp, err := app.Test(httptest.NewRequest("POST", WebhookPath, nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || called != "DOKU" {
		t.Fatalf("WebhookPath %q not served by route: status=%d vendor=%q", WebhookPath, resp.StatusCode, called)
	}
}

func TestVerifyWebhook_SignatureMustUseCurrentPath(t *testing.T) {
	c := NewClient("https://api.example.test", "client", "secret", time.Second, 1)
	body := []byte(`{"order":{"invoice_number":"INV-1","amount":1000},"transaction":{"status":"SUCCESS"}}`)

	signedWith := func(path string) map[string]string {
		return map[string]string{
			"Client-Id":         "client",
			"Request-Id":        "req-1",
			"Request-Timestamp": "2026-12-05T00:00:00Z",
			"Signature":         computeDOKUSignature("client", "req-1", "2026-12-05T00:00:00Z", path, body, "secret"),
		}
	}

	if err := c.VerifyWebhook(signedWith(WebhookPath), body); err != nil {
		t.Fatalf("signature over current path must verify: %v", err)
	}
	if err := c.VerifyWebhook(signedWith("/v1/webhooks/doku"), body); err == nil {
		t.Fatal("signature over the retired path must be rejected")
	}
}
