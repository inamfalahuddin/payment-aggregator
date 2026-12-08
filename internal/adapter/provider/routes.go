package vendor

import (
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// RouteDeps is what the router hands to every vendor's route declaration.
// It keeps vendor packages independent of the router and services: a vendor
// only knows how to name itself and how to hand a webhook to the shared pipeline.
type RouteDeps struct {
	// Webhook returns the fiber handler that receives an inbound callback for
	// the given vendor code (e.g. "XENDIT"). Signature verification and
	// persistence are shared; the vendor decides only its own path.
	Webhook func(vendorCode string) fiber.Handler
}

// RouteFunc declares one vendor's HTTP endpoints under its own group.
// Modules without endpoints leave Built.Routes nil.
type RouteFunc func(grp fiber.Router, deps RouteDeps)

// MountRoutes mounts each enabled vendor's endpoints under /<parent>/<vendor>,
// e.g. /v1/xendit/webhook. Vendors are mounted in sorted order so startup logs
// and route tables are stable.
func (r *Registry) MountRoutes(parent fiber.Router, deps RouteDeps) {
	r.mu.RLock()
	codes := make([]string, 0, len(r.entries))
	for code := range r.entries {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	r.mu.RUnlock()

	for _, code := range codes {
		r.mu.RLock()
		entry := r.entries[code]
		r.mu.RUnlock()
		if entry.Routes == nil {
			continue
		}
		entry.Routes(parent.Group("/"+strings.ToLower(code)), deps)
	}
}
