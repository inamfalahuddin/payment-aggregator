package handler

import (
	"context"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/service"

	"github.com/gofiber/fiber/v2"
)

// AdminQueryService is the read side of the admin dashboard (implemented by *service.AdminQueries).
type AdminQueryService interface {
	Summary(ctx context.Context, window string) (service.SummaryResult, error)
	Transactions(ctx context.Context, q service.TxQuery) ([]domain.TxListItem, string, error)
	Exchanges(ctx context.Context, q service.ExchangeQuery) ([]domain.ExchangeListItem, int64, error)
	Exchange(ctx context.Context, rawID string) (domain.ExchangeDetail, error)
}

type AdminQueryHandler struct {
	svc AdminQueryService
}

func NewAdminQueryHandler(svc AdminQueryService) *AdminQueryHandler {
	return &AdminQueryHandler{svc: svc}
}

// Summary handles GET /v1/admin/transactions/summary?window=1h|24h|7d|30d.
func (h *AdminQueryHandler) Summary(c *fiber.Ctx) error {
	res, err := h.svc.Summary(c.Context(), c.Query("window"))
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(res)
}

// Transactions handles GET /v1/admin/transactions. Query: window, channel, status, limit, cursor.
// The response includes next_cursor when more rows exist.
func (h *AdminQueryHandler) Transactions(c *fiber.Ctx) error {
	items, next, err := h.svc.Transactions(c.Context(), service.TxQuery{
		Window:  c.Query("window"),
		Channel: c.Query("channel"),
		Status:  c.Query("status"),
		Limit:   c.Query("limit"),
		Cursor:  c.Query("cursor"),
	})
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": items, "next_cursor": next})
}

// Logs handles GET /v1/admin/logs. Query: window, min_status, limit, before.
// The response includes next_before when more rows exist.
func (h *AdminQueryHandler) Logs(c *fiber.Ctx) error {
	items, next, err := h.svc.Exchanges(c.Context(), service.ExchangeQuery{
		Window:    c.Query("window"),
		MinStatus: c.Query("min_status"),
		Limit:     c.Query("limit"),
		Before:    c.Query("before"),
	})
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": items, "next_before": next})
}

// LogDetail handles GET /v1/admin/logs/:id, returning headers and bodies.
func (h *AdminQueryHandler) LogDetail(c *fiber.Ctx) error {
	d, err := h.svc.Exchange(c.Context(), c.Params("id"))
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(d)
}
