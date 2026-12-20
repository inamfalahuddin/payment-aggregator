package handler

import (
	"errors"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/middleware"

	"github.com/gofiber/fiber/v2"
)

// domainErrorResponse maps a domain error to the HTTP status and error code returned to
// the caller. Any error without a known mapping becomes a generic 500.
func domainErrorResponse(err error) (status int, code, msg string) {
	switch {
	case errors.Is(err, domain.ErrValidation):
		return fiber.StatusBadRequest, "VALIDATION_ERROR", err.Error()
	case errors.Is(err, domain.ErrNotFound):
		return fiber.StatusNotFound, "NOT_FOUND", err.Error()
	case errors.Is(err, domain.ErrUnauthorized):
		return fiber.StatusUnauthorized, "UNAUTHORIZED", err.Error()
	case errors.Is(err, domain.ErrForbidden):
		return fiber.StatusForbidden, "FORBIDDEN", err.Error()
	case errors.Is(err, domain.ErrInvalidStateTransition):
		return fiber.StatusConflict, "INVALID_STATE_TRANSITION", err.Error()
	case errors.Is(err, domain.ErrNoCallbackURL):
		return fiber.StatusUnprocessableEntity, "NO_CALLBACK_URL", err.Error()
	case errors.Is(err, domain.ErrNotifyInProgress):
		return fiber.StatusConflict, "NOTIFY_IN_PROGRESS", err.Error()
	case errors.Is(err, domain.ErrRefundInProgress):
		return fiber.StatusConflict, "REFUND_IN_PROGRESS", err.Error()
	case errors.Is(err, domain.ErrRefundUnresolved):
		return fiber.StatusConflict, "REFUND_UNRESOLVED", err.Error()
	case errors.Is(err, domain.ErrRefundOutcomeUnknown):
		// 5xx, so the same Idempotency-Key may be used to try again.
		return fiber.StatusServiceUnavailable, "REFUND_OUTCOME_UNKNOWN", domain.ErrRefundOutcomeUnknown.Error() + "; retry with the same amount"
	case errors.Is(err, domain.ErrVendorUnavailable):
		return fiber.StatusServiceUnavailable, "VENDOR_UNAVAILABLE", err.Error()
	default:
		return fiber.StatusInternalServerError, "INTERNAL_ERROR", "internal server error"
	}
}

func handleDomainError(c *fiber.Ctx, err error) error {
	status, code, msg := domainErrorResponse(err)
	return middleware.WriteError(c, status, code, msg)
}
