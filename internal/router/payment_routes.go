package router

import (
	"payment-aggregator/internal/middleware"

	"github.com/gofiber/fiber/v2"
)

func registerPaymentRoutes(grp fiber.Router, deps Dependencies) {
	auth := middleware.AuthHMAC(middleware.AuthConfig{
		PaymentRepo:  deps.PaymentRepo,
		Redis:        deps.Redis,
		AESMasterKey: deps.AESMasterKey,
		MaxSkewSec:   deps.HMACTimestampSkew,
	})
	idem := middleware.Idempotency(deps.Redis, deps.IdempotencyRepo, deps.IdempotencyTTL)

	grp.Use(auth)
	grp.Post("/", idem, deps.PaymentHandler.Create)
	grp.Get("/", deps.PaymentHandler.List)
	grp.Get("/:id", deps.PaymentHandler.GetByID)
	grp.Post("/:id/sync", deps.PaymentHandler.Sync)
	grp.Post("/:id/cancel", idem, deps.PaymentHandler.Cancel)
	grp.Post("/:id/refunds", idem, deps.PaymentHandler.Refund)
}
