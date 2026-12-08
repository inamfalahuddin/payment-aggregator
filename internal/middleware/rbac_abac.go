package middleware

import (
	"net/netip"

	"payment-aggregator/internal/domain"

	"github.com/gofiber/fiber/v2"
)

func RequireInternalCIDR(allowed []netip.Prefix) fiber.Handler {
	return func(c *fiber.Ctx) error {
		addr, err := netip.ParseAddr(c.IP())
		if err != nil {
			return WriteError(c, fiber.StatusForbidden, "FORBIDDEN", "invalid client IP")
		}
		addr = addr.Unmap()
		for _, prefix := range allowed {
			if prefix.Contains(addr) {
				return c.Next()
			}
		}
		return WriteError(c, fiber.StatusForbidden, "FORBIDDEN", "IP not in internal allowlist")
	}
}

func RequireRole(allowedRoles ...domain.Role) fiber.Handler {
	return func(c *fiber.Ctx) error {
		roleHeader := domain.Role(c.Get("X-Admin-Role"))
		if authCtx, ok := c.Locals(LocalAuthContext).(domain.AuthContext); ok && authCtx.Role != "" {
			roleHeader = authCtx.Role
		}
		for _, r := range allowedRoles {
			if roleHeader == r {
				return c.Next()
			}
		}
		return WriteError(c, fiber.StatusForbidden, "FORBIDDEN", "insufficient role permissions")
	}
}
