package manjo

import (
	vendor "payment-aggregator/internal/adapter/provider"

	"github.com/gofiber/fiber/v2"
)

// WebhookPath is Manjo's notify endpoint. Register this URL with Manjo:
// https://<host>/v1/manjo/webhook
const WebhookPath = "/v1/manjo/webhook"

// routes declares Manjo's own endpoints, mounted under /v1/manjo by the registry.
func routes(grp fiber.Router, deps vendor.RouteDeps) {
	grp.Post("/webhook", deps.Webhook("MANJO"))
}
