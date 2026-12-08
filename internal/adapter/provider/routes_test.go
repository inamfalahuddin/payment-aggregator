package vendor

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func init() {
	RegisterBuilder("routedvendor", func(map[string]any, Runtime) (Built, error) {
		return Built{
			Vendor:        fakeVendor{code: "ROUTEDVENDOR"},
			MaxConcurrent: 1,
			Routes: func(grp fiber.Router, deps RouteDeps) {
				grp.Post("/webhook", deps.Webhook("ROUTEDVENDOR"))
			},
		}, nil
	})
	RegisterBuilder("plainvendor", func(map[string]any, Runtime) (Built, error) {
		return Built{Vendor: fakeVendor{code: "PLAINVENDOR"}, MaxConcurrent: 1}, nil
	})
}

func TestMountRoutes_MountsOnlyVendorsWithRoutesUnderTheirName(t *testing.T) {
	reg, err := LoadRegistry(nil, Settings{Enabled: []string{"routedvendor", "plainvendor"}})
	if err != nil {
		t.Fatal(err)
	}

	app := fiber.New()
	v1 := app.Group("/v1")
	var gotCode string
	reg.MountRoutes(v1, RouteDeps{Webhook: func(code string) fiber.Handler {
		return func(c *fiber.Ctx) error {
			gotCode = code
			return c.SendString("ok")
		}
	}})

	resp, err := app.Test(httptest.NewRequest("POST", "/v1/routedvendor/webhook", nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "ok" {
		t.Fatalf("want 200 ok, got %d %q", resp.StatusCode, body)
	}
	if gotCode != "ROUTEDVENDOR" {
		t.Fatalf("webhook bound to wrong vendor code: %q", gotCode)
	}

	// The vendor without routes exposes nothing.
	resp, err = app.Test(httptest.NewRequest("POST", "/v1/plainvendor/webhook", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 404 {
		t.Fatalf("plain vendor must not be mounted, got %d", resp.StatusCode)
	}

	// The old generic path is gone.
	resp, err = app.Test(httptest.NewRequest("POST", "/v1/webhooks/routedvendor", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 404 {
		t.Fatalf("generic webhook path must be removed, got %d", resp.StatusCode)
	}
}
