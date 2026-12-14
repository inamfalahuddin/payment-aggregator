package handler

import (
	"context"
	"fmt"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/middleware"
	"payment-aggregator/internal/service"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// AdminCallbackService is the operator side of merchant callbacks (implemented by *service.CallbackNotifier).
type AdminCallbackService interface {
	Notify(ctx context.Context, direction domain.CallbackDirection, transactionID string, actor string) (service.NotifyResult, error)
	History(ctx context.Context, direction domain.CallbackDirection, transactionID string) (service.CallbackHistory, error)
}

type AdminCallbackHandler struct {
	svc AdminCallbackService
}

func NewAdminCallbackHandler(svc AdminCallbackService) *AdminCallbackHandler {
	return &AdminCallbackHandler{svc: svc}
}

// NotifyInbound handles POST /v1/admin/transactions/:id/notify (payment).
func (h *AdminCallbackHandler) NotifyInbound(c *fiber.Ctx) error {
	return h.notify(c, domain.CallbackInbound)
}

// NotifyOutbound handles POST /v1/admin/outbound/:id/notify (settlement / disbursement).
func (h *AdminCallbackHandler) NotifyOutbound(c *fiber.Ctx) error {
	return h.notify(c, domain.CallbackOutbound)
}

// HistoryInbound handles GET /v1/admin/transactions/:id/callbacks.
func (h *AdminCallbackHandler) HistoryInbound(c *fiber.Ctx) error {
	return h.history(c, domain.CallbackInbound)
}

// HistoryOutbound handles GET /v1/admin/outbound/:id/callbacks.
func (h *AdminCallbackHandler) HistoryOutbound(c *fiber.Ctx) error {
	return h.history(c, domain.CallbackOutbound)
}

func (h *AdminCallbackHandler) notify(c *fiber.Ctx, direction domain.CallbackDirection) error {
	id, ok := parseCallbackID(c)
	if !ok {
		return middleware.WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid transaction id")
	}
	// The admin API has no operator identity yet, so the actor records role, IP and request id.
	actor := fmt.Sprintf("role=%s;ip=%s;req=%s", c.Get("X-Admin-Role"), c.IP(), c.Get("X-Request-Id"))

	res, err := h.svc.Notify(c.Context(), direction, id, actor)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(res)
}

func (h *AdminCallbackHandler) history(c *fiber.Ctx, direction domain.CallbackDirection) error {
	id, ok := parseCallbackID(c)
	if !ok {
		return middleware.WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid transaction id")
	}
	res, err := h.svc.History(c.Context(), direction, id)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(res)
}

func parseCallbackID(c *fiber.Ctx) (string, bool) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return "", false
	}
	return id.String(), true
}
