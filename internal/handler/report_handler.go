package handler

import (
	"strconv"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/middleware"
	"payment-aggregator/internal/service"

	"github.com/gofiber/fiber/v2"
)

type ReportHandler struct {
	svc *service.ReportService
}

func NewReportHandler(svc *service.ReportService) *ReportHandler {
	return &ReportHandler{svc: svc}
}

func (h *ReportHandler) Monthly(c *fiber.Ctx) error {
	now := time.Now()
	year, _ := strconv.Atoi(c.Query("year", strconv.Itoa(now.Year())))
	month, _ := strconv.Atoi(c.Query("month", strconv.Itoa(int(now.Month()))))
	authCtx, _ := c.Locals(middleware.LocalAuthContext).(domain.AuthContext)

	rows, err := h.svc.Monthly(c.Context(), authCtx.MerchantID, year, month)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": rows})
}

func (h *ReportHandler) Quarterly(c *fiber.Ctx) error {
	now := time.Now()
	year, _ := strconv.Atoi(c.Query("year", strconv.Itoa(now.Year())))
	defaultQ := (int(now.Month())-1)/3 + 1
	quarter, _ := strconv.Atoi(c.Query("quarter", strconv.Itoa(defaultQ)))
	authCtx, _ := c.Locals(middleware.LocalAuthContext).(domain.AuthContext)

	rows, err := h.svc.Quarterly(c.Context(), authCtx.MerchantID, year, quarter)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": rows})
}
