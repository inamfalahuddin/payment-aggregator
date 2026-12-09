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
	Outbounds(ctx context.Context, q service.OutboundQuery) ([]domain.OutboundListItem, string, error)
	Exchanges(ctx context.Context, q service.ExchangeQuery) ([]domain.ExchangeListItem, int64, error)
	Exchange(ctx context.Context, rawID string) (domain.ExchangeDetail, error)
	TransactionVendorCalls(ctx context.Context, rawID string) ([]domain.VendorCallItem, error)
	MerchantBalances(ctx context.Context) (domain.MerchantBalanceReport, error)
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

// Transactions handles GET /v1/admin/transactions (incoming, transaction.inbound).
// Query: window, channel, vendor, status, q (search), paid_from, paid_to (YYYY-MM-DD, WIB), limit, cursor.
// The response includes next_cursor when more rows exist.
func (h *AdminQueryHandler) Transactions(c *fiber.Ctx) error {
	items, next, err := h.svc.Transactions(c.Context(), service.TxQuery{
		Window:   c.Query("window"),
		Channel:  c.Query("channel"),
		Vendor:   c.Query("vendor"),
		Status:   c.Query("status"),
		Search:   c.Query("q"),
		PaidFrom: c.Query("paid_from"),
		PaidTo:   c.Query("paid_to"),
		Limit:    c.Query("limit"),
		Cursor:   c.Query("cursor"),
	})
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": items, "next_cursor": next})
}

// Outbounds handles GET /v1/admin/outbound (outgoing, transaction.outbound).
// Query: window, vendor, status, created_from, created_to (YYYY-MM-DD, WIB), limit, cursor.
// The response includes next_cursor when more rows exist.
func (h *AdminQueryHandler) Outbounds(c *fiber.Ctx) error {
	items, next, err := h.svc.Outbounds(c.Context(), service.OutboundQuery{
		Window:      c.Query("window"),
		Vendor:      c.Query("vendor"),
		Status:      c.Query("status"),
		CreatedFrom: c.Query("created_from"),
		CreatedTo:   c.Query("created_to"),
		Limit:       c.Query("limit"),
		Cursor:      c.Query("cursor"),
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

// Merchants handles GET /v1/admin/merchants: merchants with floating and payable balances.
func (h *AdminQueryHandler) Merchants(c *fiber.Ctx) error {
	report, err := h.svc.MerchantBalances(c.Context())
	if err != nil {
		return handleDomainError(c, err)
	}
	if report.Items == nil {
		report.Items = []domain.MerchantBalance{}
	}
	return c.Status(fiber.StatusOK).JSON(report)
}

// VendorCalls handles GET /v1/admin/transactions/:id/vendor-calls. It returns the
// vendor call attempts of one transaction, newest first, under "data".
func (h *AdminQueryHandler) VendorCalls(c *fiber.Ctx) error {
	items, err := h.svc.TransactionVendorCalls(c.Context(), c.Params("id"))
	if err != nil {
		return handleDomainError(c, err)
	}
	if items == nil {
		items = []domain.VendorCallItem{}
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": items})
}

// LogDetail handles GET /v1/admin/logs/:id, returning headers and bodies.
func (h *AdminQueryHandler) LogDetail(c *fiber.Ctx) error {
	d, err := h.svc.Exchange(c.Context(), c.Params("id"))
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(d)
}
