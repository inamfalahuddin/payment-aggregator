package middleware

import (
	"strconv"
	"strings"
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
			path = strings.Clone(c.Path())
		}
		// Prometheus keeps label values forever, but Fiber's strings point into a
		// buffer the next request reuses. Without a copy the stored labels change.
		method := strings.Clone(c.Method())

		errCat := "none"
		if status >= 500 {
			errCat = "internal_or_vendor"
		} else if status >= 400 {
			errCat = "merchant_client"
		}

		m.HTTPRequestsTotal.WithLabelValues(method, path, strconv.Itoa(status), errCat).Inc()
		m.HTTPRequestDuration.WithLabelValues(method, path).Observe(time.Since(start).Seconds())
		return err
	}
}
