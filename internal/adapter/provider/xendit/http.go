package xendit

import (
	vendor "payment-aggregator/internal/adapter/provider"

	"github.com/gofiber/fiber/v2"
)

// WebhookPath is Xendit's callback endpoint. Register this URL in the Xendit
// dashboard: https://<host>/v1/xendit/webhook
const WebhookPath = "/v1/xendit/webhook"

// routes declares Xendit's own endpoints, mounted under /v1/xendit by the registry.
func routes(grp fiber.Router, deps vendor.RouteDeps) {
	grp.Post("/webhook", deps.Webhook("XENDIT"))
}
