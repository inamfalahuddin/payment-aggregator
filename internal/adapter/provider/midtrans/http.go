package midtrans

import (
	vendor "payment-aggregator/internal/adapter/provider"

	"github.com/gofiber/fiber/v2"
)

// WebhookPath is Midtrans' HTTP notification endpoint. Register this URL in the
// Midtrans dashboard (Payment Notification URL): https://<host>/v1/midtrans/webhook
const WebhookPath = "/v1/midtrans/webhook"

// routes declares Midtrans' own endpoints, mounted under /v1/midtrans by the registry.
func routes(grp fiber.Router, deps vendor.RouteDeps) {
	grp.Post("/webhook", deps.Webhook("MIDTRANS"))
}
