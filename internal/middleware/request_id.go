package middleware

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

const (
	LocalRequestID     = "request_id"
	LocalCorrelationID = "correlation_id"
	LocalAuthContext   = "auth_ctx"
)

func RequestID() fiber.Handler {
	return func(c *fiber.Ctx) error {
		reqID := c.Get("X-Request-ID")
		if reqID == "" {
			reqID = "req_" + uuid.NewString()
		}
		corrID := c.Get("X-Correlation-ID")
		if corrID == "" {
			corrID = "corr_" + uuid.NewString()
		}
		c.Locals(LocalRequestID, reqID)
		c.Locals(LocalCorrelationID, corrID)
		c.Set("X-Request-ID", reqID)
		c.Set("X-Correlation-ID", corrID)
		return c.Next()
	}
}

func WriteError(c *fiber.Ctx, status int, code, msg string) error {
	reqID, _ := c.Locals(LocalRequestID).(string)
	return c.Status(status).JSON(fiber.Map{
		"error": fiber.Map{
			"code":       code,
			"message":    msg,
			"request_id": reqID,
		},
	})
}
