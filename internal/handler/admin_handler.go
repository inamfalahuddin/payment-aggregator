package handler

import (
	"strings"

	"payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/middleware"

	"github.com/bytedance/sonic"
	"github.com/gofiber/fiber/v2"
)

type AdminHandler struct {
	registry *vendor.Registry
}

func NewAdminHandler(registry *vendor.Registry) *AdminHandler {
	return &AdminHandler{registry: registry}
}

type circuitControlRequest struct {
	Action string `json:"action"`
}

func (h *AdminHandler) ControlCircuit(c *fiber.Ctx) error {
	var req circuitControlRequest
	if err := sonic.Unmarshal(c.Body(), &req); err != nil {
		return middleware.WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid JSON payload")
	}
	vendorCode := strings.ToUpper(c.Params("vendor"))
	if err := h.registry.SetCircuitState(vendorCode, strings.ToUpper(req.Action)); err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"vendor": vendorCode,
		"action": strings.ToUpper(req.Action),
	})
}
