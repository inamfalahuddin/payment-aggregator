package middleware

import (
	"strconv"
	"time"

	"payment-aggregator/internal/observability"

	"github.com/gofiber/fiber/v2"
)

func Metrics(m *observability.Metrics) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if m == nil {
			return c.Next()
		}
		start := time.Now()
		err := c.Next()
		status := c.Response().StatusCode()
		path := c.Route().Path
		if path == "" {
			path = c.Path()
		}

		errCat := "none"
		if status >= 500 {
			errCat = "internal_or_vendor"
		} else if status >= 400 {
			errCat = "merchant_client"
		}

		m.HTTPRequestsTotal.WithLabelValues(c.Method(), path, strconv.Itoa(status), errCat).Inc()
		m.HTTPRequestDuration.WithLabelValues(c.Method(), path).Observe(time.Since(start).Seconds())
		return err
	}
}
