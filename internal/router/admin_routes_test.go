package router

import (
	"context"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/channel"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/handler"
	"payment-aggregator/internal/service"

	"github.com/gofiber/fiber/v2"
)

type stubChannels struct{}

func (stubChannels) List(context.Context) ([]domain.Channel, error) { return nil, nil }
func (stubChannels) Get(context.Context, string) (domain.Channel, error) {
	return domain.Channel{}, domain.ErrNotFound
}
func (stubChannels) Save(_ context.Context, ch domain.Channel) (domain.Channel, error) {
	return ch, nil
}
func (stubChannels) Delete(context.Context, string) error { return nil }

type stubQueryStore struct{}

func (stubQueryStore) ChannelSummaries(context.Context, time.Time, time.Time) ([]domain.ChannelSummary, error) {
	return nil, nil
}
func (stubQueryStore) ListTransactions(context.Context, domain.TxFilter) ([]domain.TxListItem, error) {
	return nil, nil
}
func (stubQueryStore) ListOutbounds(context.Context, domain.OutboundFilter) ([]domain.OutboundListItem, error) {
	return []domain.OutboundListItem{}, nil
}

func (stubQueryStore) ListExchanges(context.Context, domain.ExchangeFilter) ([]domain.ExchangeListItem, error) {
	return nil, nil
}
func (stubQueryStore) GetExchange(context.Context, int64) (domain.ExchangeDetail, error) {
	return domain.ExchangeDetail{}, domain.ErrNotFound
}

type stubVendors struct{}

func (stubVendors) Codes() []string                  { return []string{"XENDIT"} }
func (stubVendors) CircuitStates() map[string]string { return map[string]string{"XENDIT": "CLOSED"} }

// The admin group must reject callers without the ADMIN role and let admins through.
func TestAdminRoutes_RequireAdminRole(t *testing.T) {
	deps := Dependencies{
		InternalAllowCIDRs: []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")},
		ChannelHandler:     handler.NewChannelHandler(stubChannels{}, stubVendors{}, channel.NewHealth(3, 0, nil)),
		AdminQueryHandler:  handler.NewAdminQueryHandler(service.NewAdminQueries(stubQueryStore{})),
	}
	app := fiber.New()
	registerAdminRoutes(app.Group("/v1"), deps)

	cases := []struct {
		name, method, path, role string
		want                     int
	}{
		{"no role on list", "GET", "/v1/admin/channels", "", 403},
		{"admin on list", "GET", "/v1/admin/channels", "ADMIN", 200},
		{"admin on health", "GET", "/v1/admin/vendors/health", "ADMIN", 200},
		{"viewer on health", "GET", "/v1/admin/vendors/health", "VIEWER", 403},
		{"admin on put", "PUT", "/v1/admin/channels/qris", "ADMIN", 200},
		{"admin on missing get", "GET", "/v1/admin/channels/nope", "ADMIN", 404},
		{"no role on summary", "GET", "/v1/admin/transactions/summary", "", 403},
		{"admin on summary", "GET", "/v1/admin/transactions/summary", "ADMIN", 200},
		{"admin on logs", "GET", "/v1/admin/logs", "ADMIN", 200},
		{"admin on log detail missing", "GET", "/v1/admin/logs/9", "ADMIN", 404},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.path, nil)
		if c.method == "PUT" {
			req = httptest.NewRequest(c.method, c.path, strings.NewReader(`{"name":"QRIS","vendors":[{"vendor_code":"XENDIT","priority":1}]}`))
			req.Header.Set("Content-Type", "application/json")
		}
		if c.role != "" {
			req.Header.Set("X-Admin-Role", c.role)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != c.want {
			t.Errorf("%s: want %d, got %d", c.name, c.want, resp.StatusCode)
		}
	}
}
