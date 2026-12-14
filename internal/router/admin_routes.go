package router

import (
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/middleware"

	"github.com/gofiber/fiber/v2"
)

// registerAdminRoutes mounts the internal admin API. Every route needs an
// allowed client IP and the ADMIN role.
func registerAdminRoutes(v1 fiber.Router, deps Dependencies) {
	guard := middleware.RequireInternalCIDR(deps.InternalAllowCIDRs)
	role := middleware.RequireRole(domain.RoleAdmin)

	v1.Post("/:vendor/circuit", guard, role, deps.AdminHandler.ControlCircuit)

	admin := v1.Group("/admin", guard, role)
	admin.Get("/channels", deps.ChannelHandler.ListChannels)
	admin.Get("/channels/:code", deps.ChannelHandler.GetChannel)
	admin.Put("/channels/:code", deps.ChannelHandler.SaveChannel)
	admin.Delete("/channels/:code", deps.ChannelHandler.DeleteChannel)
	admin.Get("/vendors/health", deps.ChannelHandler.VendorHealth)

	admin.Get("/transactions/summary", deps.AdminQueryHandler.Summary)
	admin.Get("/transactions", deps.AdminQueryHandler.Transactions)
	// Operator actions on any merchant's payment: expire a QR, or refund it.
	admin.Get("/transactions/:id/vendor-calls", deps.AdminQueryHandler.VendorCalls)
	admin.Get("/merchants", deps.AdminQueryHandler.Merchants)
	admin.Post("/transactions/:id/cancel", deps.PaymentHandler.AdminCancel)
	admin.Post("/transactions/:id/refund", deps.PaymentHandler.AdminRefund)
	admin.Get("/outbound", deps.AdminQueryHandler.Outbounds)
	// Merchant callbacks: manual Notify and per-transaction delivery history.
	admin.Post("/transactions/:id/notify", deps.AdminCallbackHandler.NotifyInbound)
	admin.Get("/transactions/:id/callbacks", deps.AdminCallbackHandler.HistoryInbound)
	admin.Post("/outbound/:id/notify", deps.AdminCallbackHandler.NotifyOutbound)
	admin.Get("/outbound/:id/callbacks", deps.AdminCallbackHandler.HistoryOutbound)
	admin.Get("/logs", deps.AdminQueryHandler.Logs)
	admin.Get("/logs/:id", deps.AdminQueryHandler.LogDetail)
}
