package nonsnap

import (
	vendor "payment-aggregator/internal/adapter/provider"

	"github.com/gofiber/fiber/v2"
)

// WebhookPath is DOKU's callback endpoint. It is also the request target that
// DOKU signs, so the route and the signature check must use this exact value.
// Register this URL in the DOKU dashboard: https://<host>/v1/doku/webhook
const WebhookPath = "/v1/doku/webhook"

// routes declares DOKU's own endpoints, mounted under /v1/doku by the registry.
// The sub-path below plus that mount prefix must equal WebhookPath.
func routes(grp fiber.Router, deps vendor.RouteDeps) {
	grp.Post("/webhook", deps.Webhook("DOKU"))
}
