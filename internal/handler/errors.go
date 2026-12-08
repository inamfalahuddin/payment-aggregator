package handler

import (
	"errors"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/middleware"

	"github.com/gofiber/fiber/v2"
)

func handleDomainError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, domain.ErrValidation):
		return middleware.WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	case errors.Is(err, domain.ErrNotFound):
		return middleware.WriteError(c, fiber.StatusNotFound, "NOT_FOUND", err.Error())
	case errors.Is(err, domain.ErrUnauthorized):
		return middleware.WriteError(c, fiber.StatusUnauthorized, "UNAUTHORIZED", err.Error())
	case errors.Is(err, domain.ErrForbidden):
		return middleware.WriteError(c, fiber.StatusForbidden, "FORBIDDEN", err.Error())
	case errors.Is(err, domain.ErrInvalidStateTransition):
		return middleware.WriteError(c, fiber.StatusConflict, "INVALID_STATE_TRANSITION", err.Error())
	case errors.Is(err, domain.ErrVendorUnavailable):
		return middleware.WriteError(c, fiber.StatusServiceUnavailable, "VENDOR_UNAVAILABLE", err.Error())
	default:
		return middleware.WriteError(c, fiber.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
	}
}
