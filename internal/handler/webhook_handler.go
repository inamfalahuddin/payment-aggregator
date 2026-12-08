package handler

import (
	"payment-aggregator/internal/service"

	"github.com/gofiber/fiber/v2"
)

type WebhookHandler struct {
	svc *service.WebhookService
}

func NewWebhookHandler(svc *service.WebhookService) *WebhookHandler {
	return &WebhookHandler{svc: svc}
}

// ReceiveFor returns the callback handler for one vendor. Each vendor module
// mounts it on its own path (see provider/<name>/http.go); the vendor code is
// fixed by the module, not read from the URL.
func (h *WebhookHandler) ReceiveFor(vendorCode string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		headers := make(map[string]string)
		c.Request().Header.VisitAll(func(k, v []byte) {
			headers[string(k)] = string(v)
		})
		if err := h.svc.HandleVendorWebhook(c.Context(), vendorCode, headers, c.Body()); err != nil {
			return handleDomainError(c, err)
		}
		return c.Status(fiber.StatusOK).JSON(fiber.Map{"status": "accepted"})
	}
}
