package middleware

import (
	"time"

	"payment-aggregator/internal/domain"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"
)

func Logger(log zerolog.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		start := time.Now()
		err := c.Next()
		latencyMs := float64(time.Since(start).Microseconds()) / 1000.0

		reqID, _ := c.Locals(LocalRequestID).(string)
		corrID, _ := c.Locals(LocalCorrelationID).(string)
		authCtx, _ := c.Locals(LocalAuthContext).(domain.AuthContext)

		ev := log.Info()
		if c.Response().StatusCode() >= 500 {
			ev = log.Error()
		}
		ev.Str("request_id", reqID).
			Str("correlation_id", corrID).
			Str("merchant_id", authCtx.MerchantID).
			Str("method", c.Method()).
			Str("path", c.Path()).
			Int("status_code", c.Response().StatusCode()).
			Float64("latency_ms", latencyMs).
			Msg("http_request")
		return err
	}
}
