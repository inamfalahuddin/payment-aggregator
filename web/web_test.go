package web

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func newApp() *fiber.App {
	app := fiber.New()
	app.Get("/dashboard", Handler("/dashboard"))
	app.Get("/dashboard/*", Handler("/dashboard"))
	return app
}

func get(t *testing.T, app *fiber.App, path string) (int, string, string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", path, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
}

func TestHandler_ServesIndexAndModules(t *testing.T) {
	app := newApp()

	status, ct, body := get(t, app, "/dashboard/")
	if status != 200 || !strings.HasPrefix(ct, "text/html") || !strings.Contains(body, "Payment Aggregator") {
		t.Fatalf("index: status=%d type=%q", status, ct)
	}
	if status, _, _ = get(t, app, "/dashboard"); status != 200 {
		t.Fatalf("/dashboard without slash must serve index, got %d", status)
	}

	status, ct, body = get(t, app, "/dashboard/js/app.js")
	if status != 200 || !strings.HasPrefix(ct, "text/javascript") || !strings.Contains(body, "createMonitor") {
		t.Fatalf("module: status=%d type=%q", status, ct)
	}
	if status, ct, _ = get(t, app, "/dashboard/app.css"); status != 200 || !strings.HasPrefix(ct, "text/css") {
		t.Fatalf("css: status=%d type=%q", status, ct)
	}
	if status, _, _ = get(t, app, "/dashboard/js/pages/channel.js"); status != 200 {
		t.Fatalf("page module: %d", status)
	}
}

func TestHandler_RejectsMissingAndUnsafePaths(t *testing.T) {
	app := newApp()
	for _, p := range []string{
		"/dashboard/nope.js",
		"/dashboard/js",
		"/dashboard/js/../../web.go",
		"/dashboard/..%2Fembed.go",
		"/dashboard/embed.go",
	} {
		if status, _, _ := get(t, app, p); status != 404 {
			t.Errorf("%s: want 404, got %d", p, status)
		}
	}
}
