package router

import (
	"payment-aggregator/internal/middleware"

	"github.com/gofiber/fiber/v2"
)

func registerReportRoutes(grp fiber.Router, deps Dependencies) {
	auth := middleware.AuthHMAC(middleware.AuthConfig{
		PaymentRepo:  deps.PaymentRepo,
		Redis:        deps.Redis,
		AESMasterKey: deps.AESMasterKey,
		MaxSkewSec:   deps.HMACTimestampSkew,
	})

	grp.Use(auth)
	grp.Get("/monthly", deps.ReportHandler.Monthly)
	grp.Get("/quarterly", deps.ReportHandler.Quarterly)
}
