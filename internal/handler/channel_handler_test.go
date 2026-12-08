package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/channel"
	"payment-aggregator/internal/domain"

	"github.com/gofiber/fiber/v2"
)

type fakeChannelService struct {
	channels map[string]domain.Channel
	saved    []domain.Channel
}

func (f *fakeChannelService) List(context.Context) ([]domain.Channel, error) {
	out := []domain.Channel{}
	for _, c := range f.channels {
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeChannelService) Get(_ context.Context, code string) (domain.Channel, error) {
	c, ok := f.channels[code]
	if !ok {
		return domain.Channel{}, fmt.Errorf("%w: channel %s", domain.ErrNotFound, code)
	}
	return c, nil
}

func (f *fakeChannelService) Save(_ context.Context, ch domain.Channel) (domain.Channel, error) {
	if ch.Code == "BAD" {
		return domain.Channel{}, fmt.Errorf("%w: nope", domain.ErrValidation)
	}
	f.saved = append(f.saved, ch)
	if f.channels == nil {
		f.channels = map[string]domain.Channel{}
	}
	f.channels[ch.Code] = ch
	return ch, nil
}

func (f *fakeChannelService) Delete(_ context.Context, code string) error {
	if _, ok := f.channels[code]; !ok {
		return fmt.Errorf("%w: channel %s", domain.ErrNotFound, code)
	}
	delete(f.channels, code)
	return nil
}

type fakeDirectory struct{}

func (fakeDirectory) Codes() []string { return []string{"A", "B"} }
func (fakeDirectory) CircuitStates() map[string]string {
	return map[string]string{"A": "OPEN", "B": "CLOSED"}
}

func newChannelApp(svc *fakeChannelService, health *channel.Health) *fiber.App {
	h := NewChannelHandler(svc, fakeDirectory{}, health)
	app := fiber.New()
	app.Get("/admin/channels", h.ListChannels)
	app.Get("/admin/channels/:code", h.GetChannel)
	app.Put("/admin/channels/:code", h.SaveChannel)
	app.Delete("/admin/channels/:code", h.DeleteChannel)
	app.Get("/admin/vendors/health", h.VendorHealth)
	return app
}

func doRequest(t *testing.T, app *fiber.App, method, path, body string) (int, string) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestChannelHandler_SaveReplacesVendorsAndDefaultsEnabled(t *testing.T) {
	svc := &fakeChannelService{}
	app := newChannelApp(svc, channel.NewHealth(3, time.Minute, nil))

	status, body := doRequest(t, app, "PUT", "/admin/channels/qris", `{
		"name": "QRIS",
		"vendors": [
			{"vendor_code": "B", "priority": 2},
			{"vendor_code": "A", "priority": 1, "enabled": false}
		]
	}`)
	if status != 200 {
		t.Fatalf("want 200, got %d: %s", status, body)
	}
	if len(svc.saved) != 1 {
		t.Fatalf("service not called once: %d", len(svc.saved))
	}
	got := svc.saved[0]
	if got.Code != "qris" || !got.Enabled {
		t.Fatalf("channel must default to enabled and keep the path code: %+v", got)
	}
	if !got.Vendors[0].Enabled || got.Vendors[1].Enabled {
		t.Fatalf("omitted vendor enabled must default to true, explicit false must stay false: %+v", got.Vendors)
	}
}

func TestChannelHandler_SaveRejectsBadJSON(t *testing.T) {
	app := newChannelApp(&fakeChannelService{}, channel.NewHealth(3, time.Minute, nil))
	status, body := doRequest(t, app, "PUT", "/admin/channels/qris", `{"vendors": [`)
	if status != 400 || !strings.Contains(body, "VALIDATION_ERROR") {
		t.Fatalf("want 400 VALIDATION_ERROR, got %d %s", status, body)
	}
}

func TestChannelHandler_SaveMapsValidationError(t *testing.T) {
	app := newChannelApp(&fakeChannelService{}, channel.NewHealth(3, time.Minute, nil))
	status, _ := doRequest(t, app, "PUT", "/admin/channels/BAD", `{"vendors": []}`)
	if status != 400 {
		t.Fatalf("want 400 from domain validation, got %d", status)
	}
}

func TestChannelHandler_GetListDelete(t *testing.T) {
	svc := &fakeChannelService{channels: map[string]domain.Channel{
		"QRIS": {Code: "QRIS", Name: "QRIS", Enabled: true, Vendors: []domain.ChannelVendor{
			{VendorCode: "A", Priority: 1, Enabled: true},
		}},
	}}
	app := newChannelApp(svc, channel.NewHealth(3, time.Minute, nil))

	status, body := doRequest(t, app, "GET", "/admin/channels/QRIS", "")
	if status != 200 {
		t.Fatalf("get: %d %s", status, body)
	}
	var one channelResponse
	if err := json.Unmarshal([]byte(body), &one); err != nil {
		t.Fatal(err)
	}
	if one.Code != "QRIS" || len(one.Vendors) != 1 || one.Vendors[0].VendorCode != "A" {
		t.Fatalf("unexpected channel body: %+v", one)
	}

	status, body = doRequest(t, app, "GET", "/admin/channels", "")
	if status != 200 || !strings.Contains(body, `"data"`) {
		t.Fatalf("list: %d %s", status, body)
	}

	if status, _ = doRequest(t, app, "GET", "/admin/channels/NOPE", ""); status != 404 {
		t.Fatalf("missing channel must be 404, got %d", status)
	}
	if status, _ = doRequest(t, app, "DELETE", "/admin/channels/QRIS", ""); status != 204 {
		t.Fatalf("delete: want 204, got %d", status)
	}
	if status, _ = doRequest(t, app, "DELETE", "/admin/channels/QRIS", ""); status != 404 {
		t.Fatalf("second delete: want 404, got %d", status)
	}
}

func TestChannelHandler_VendorHealthCombinesCircuitAndRouting(t *testing.T) {
	health := channel.NewHealth(1, time.Minute, nil)
	health.Record("A", fmt.Errorf("%w: open", domain.ErrVendorUnavailable))
	app := newChannelApp(&fakeChannelService{}, health)

	status, body := doRequest(t, app, "GET", "/admin/vendors/health", "")
	if status != 200 {
		t.Fatalf("want 200, got %d", status)
	}
	var resp struct {
		Data []vendorHealthResponse `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Data) != 2 {
		t.Fatalf("want two vendors, got %d", len(resp.Data))
	}
	a := resp.Data[0]
	if a.Vendor != "A" || a.Circuit != "OPEN" || a.Healthy || a.ConsecutiveFailures != 1 {
		t.Fatalf("A must show open circuit and unhealthy routing: %+v", a)
	}
	b := resp.Data[1]
	if b.Vendor != "B" || b.Circuit != "CLOSED" || !b.Healthy {
		t.Fatalf("B must be closed and healthy: %+v", b)
	}
}
