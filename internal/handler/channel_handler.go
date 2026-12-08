package handler

import (
	"context"

	"payment-aggregator/internal/channel"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/middleware"

	"github.com/bytedance/sonic"
	"github.com/gofiber/fiber/v2"
)

// ChannelService is the channel administration service (implemented by *channel.Admin).
type ChannelService interface {
	List(ctx context.Context) ([]domain.Channel, error)
	Get(ctx context.Context, code string) (domain.Channel, error)
	Save(ctx context.Context, ch domain.Channel) (domain.Channel, error)
	Delete(ctx context.Context, code string) error
}

// VendorDirectory lists the loaded vendors and their circuit breaker state
// (implemented by *vendor.Registry).
type VendorDirectory interface {
	Codes() []string
	CircuitStates() map[string]string
}

// HealthSource reports channel-routing health per vendor (implemented by *channel.Health).
type HealthSource interface {
	Snapshot(vendors []string) []channel.HealthStatus
}

type ChannelHandler struct {
	channels ChannelService
	vendors  VendorDirectory
	health   HealthSource
}

func NewChannelHandler(channels ChannelService, vendors VendorDirectory, health HealthSource) *ChannelHandler {
	return &ChannelHandler{channels: channels, vendors: vendors, health: health}
}

type channelVendorRequest struct {
	VendorCode string `json:"vendor_code"`
	Priority   int    `json:"priority"`
	Enabled    *bool  `json:"enabled"`
}

type channelRequest struct {
	Name    string                 `json:"name"`
	Enabled *bool                  `json:"enabled"`
	Vendors []channelVendorRequest `json:"vendors"`
}

type channelVendorResponse struct {
	VendorCode string `json:"vendor_code"`
	Priority   int    `json:"priority"`
	Enabled    bool   `json:"enabled"`
}

type channelResponse struct {
	Code    string                  `json:"code"`
	Name    string                  `json:"name"`
	Enabled bool                    `json:"enabled"`
	Vendors []channelVendorResponse `json:"vendors"`
}

type vendorHealthResponse struct {
	Vendor              string `json:"vendor"`
	Circuit             string `json:"circuit"`
	Healthy             bool   `json:"healthy"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	UnhealthyUntil      int64  `json:"unhealthy_until"`
	LastError           string `json:"last_error,omitempty"`
	LastErrorAt         int64  `json:"last_error_at"`
}

// ListChannels handles GET /v1/admin/channels.
func (h *ChannelHandler) ListChannels(c *fiber.Ctx) error {
	list, err := h.channels.List(c.Context())
	if err != nil {
		return handleDomainError(c, err)
	}
	out := make([]channelResponse, 0, len(list))
	for _, ch := range list {
		out = append(out, toChannelResponse(ch))
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": out})
}

// GetChannel handles GET /v1/admin/channels/:code.
func (h *ChannelHandler) GetChannel(c *fiber.Ctx) error {
	ch, err := h.channels.Get(c.Context(), c.Params("code"))
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(toChannelResponse(ch))
}

// SaveChannel handles PUT /v1/admin/channels/:code. The body replaces the
// channel's vendor list. Omitted "enabled" flags default to true.
func (h *ChannelHandler) SaveChannel(c *fiber.Ctx) error {
	var req channelRequest
	if err := sonic.Unmarshal(c.Body(), &req); err != nil {
		return middleware.WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid JSON payload")
	}
	ch := domain.Channel{
		Code:    c.Params("code"),
		Name:    req.Name,
		Enabled: boolOr(req.Enabled, true),
	}
	for _, v := range req.Vendors {
		ch.Vendors = append(ch.Vendors, domain.ChannelVendor{
			VendorCode: v.VendorCode,
			Priority:   v.Priority,
			Enabled:    boolOr(v.Enabled, true),
		})
	}
	saved, err := h.channels.Save(c.Context(), ch)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(toChannelResponse(saved))
}

// DeleteChannel handles DELETE /v1/admin/channels/:code.
func (h *ChannelHandler) DeleteChannel(c *fiber.Ctx) error {
	if err := h.channels.Delete(c.Context(), c.Params("code")); err != nil {
		return handleDomainError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// VendorHealth handles GET /v1/admin/vendors/health. It combines the circuit
// breaker state with the channel-routing health check.
func (h *ChannelHandler) VendorHealth(c *fiber.Ctx) error {
	codes := h.vendors.Codes()
	circuits := h.vendors.CircuitStates()
	snap := h.health.Snapshot(codes)
	out := make([]vendorHealthResponse, 0, len(snap))
	for _, s := range snap {
		out = append(out, vendorHealthResponse{
			Vendor:              s.Vendor,
			Circuit:             circuits[s.Vendor],
			Healthy:             s.Healthy,
			ConsecutiveFailures: s.ConsecutiveFailures,
			UnhealthyUntil:      s.UnhealthyUntil,
			LastError:           s.LastError,
			LastErrorAt:         s.LastErrorAt,
		})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": out})
}

func toChannelResponse(ch domain.Channel) channelResponse {
	vendors := make([]channelVendorResponse, 0, len(ch.Vendors))
	for _, v := range ch.Vendors {
		vendors = append(vendors, channelVendorResponse{VendorCode: v.VendorCode, Priority: v.Priority, Enabled: v.Enabled})
	}
	return channelResponse{Code: ch.Code, Name: ch.Name, Enabled: ch.Enabled, Vendors: vendors}
}

func boolOr(v *bool, def bool) bool {
	if v == nil {
		return def
	}
	return *v
}
