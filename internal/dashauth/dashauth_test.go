package dashauth

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

func newTestAuth(t *testing.T, ttl time.Duration) (*Auth, *time.Time) {
	t.Helper()
	a, err := New("admin", "s3cret-pass", ttl)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	clock := time.Unix(1_800_000_000, 0)
	a.now = func() time.Time { return clock }
	return a, &clock
}

func TestNew_RequiresCredentialsAndTTL(t *testing.T) {
	if _, err := New("", "x", time.Hour); err == nil {
		t.Fatal("empty username must be refused")
	}
	if _, err := New("u", "", time.Hour); err == nil {
		t.Fatal("empty password must be refused")
	}
	if _, err := New("u", "p", 0); err == nil {
		t.Fatal("non-positive ttl must be refused")
	}
}

func TestCredentials(t *testing.T) {
	a, _ := newTestAuth(t, time.Hour)
	if !a.Credentials("admin", "s3cret-pass") {
		t.Fatal("correct credentials must pass")
	}
	for name, c := range map[string][2]string{
		"wrong password": {"admin", "nope"},
		"wrong user":     {"root", "s3cret-pass"},
		"both wrong":     {"", ""},
		"prefix only":    {"admin", "s3cret"},
	} {
		if a.Credentials(c[0], c[1]) {
			t.Fatalf("%s must be refused", name)
		}
	}
}

func TestToken_ValidUntilExpiry(t *testing.T) {
	a, clock := newTestAuth(t, time.Hour)
	token := a.issue()

	if !a.valid(token) {
		t.Fatal("fresh token must be valid")
	}
	*clock = clock.Add(59 * time.Minute)
	if !a.valid(token) {
		t.Fatal("token must be valid before its ttl ends")
	}
	*clock = clock.Add(2 * time.Minute)
	if a.valid(token) {
		t.Fatal("token must expire after the ttl")
	}
}

func TestToken_TamperedOrForeignIsRejected(t *testing.T) {
	a, clock := newTestAuth(t, time.Hour)
	token := a.issue()

	// Extend the expiry without re-signing.
	parts := strings.SplitN(token, ".", 2)
	forged := "9999999999." + parts[1]
	if a.valid(forged) {
		t.Fatal("token with a changed expiry must be rejected")
	}
	if a.valid("") || a.valid("no-dot") || a.valid("123.!!!") {
		t.Fatal("malformed tokens must be rejected")
	}

	// A token from another process (another random key) must not work here.
	other, _ := newTestAuth(t, time.Hour)
	other.now = func() time.Time { return *clock }
	if a.valid(other.issue()) {
		t.Fatal("token signed with another key must be rejected")
	}
}

func dashboardApp(a *Auth) *fiber.App {
	app := fiber.New()
	app.Get("/dashboard/login", func(c *fiber.Ctx) error { return c.SendString("LOGIN PAGE") })
	app.Post("/dashboard/login", a.Login)
	app.Post("/dashboard/logout", a.Logout)
	app.Get("/dashboard", a.Guard(func(c *fiber.Ctx) error { return c.SendString("DASHBOARD") }))
	app.Get("/dashboard/*", a.Guard(func(c *fiber.Ctx) error { return c.SendString("ASSET " + c.Path()) }))
	return app
}

func do(t *testing.T, app *fiber.App, req *http.Request) *http.Response {
	t.Helper()
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request %s %s: %v", req.Method, req.URL.Path, err)
	}
	return res
}

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func sessionCookie(t *testing.T, res *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range res.Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	t.Fatal("login must set the session cookie")
	return nil
}

func loginRequest(user, pass string) *http.Request {
	payload := `{"username":"` + user + `","password":"` + pass + `"}`
	req := httptest.NewRequest(http.MethodPost, "/dashboard/login", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestGuard_RedirectsWithoutSessionAndKeepsLoginAssets(t *testing.T) {
	a, _ := newTestAuth(t, time.Hour)
	app := dashboardApp(a)

	res := do(t, app, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/dashboard/login" {
		t.Fatalf("anonymous dashboard must redirect to login, got %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	res = do(t, app, httptest.NewRequest(http.MethodGet, "/dashboard/js/app.js", nil))
	if res.StatusCode != http.StatusFound {
		t.Fatalf("anonymous app script must be refused, got %d", res.StatusCode)
	}
	res = do(t, app, httptest.NewRequest(http.MethodGet, "/dashboard/app.css", nil))
	if got := body(t, res); got != "ASSET /dashboard/app.css" {
		t.Fatalf("login stylesheet must stay public, got %q", got)
	}
	res = do(t, app, httptest.NewRequest(http.MethodGet, "/dashboard/js/theme.js", nil))
	if got := body(t, res); got != "ASSET /dashboard/js/theme.js" {
		t.Fatalf("login theme script must stay public, got %q", got)
	}
}

func TestLogin_SuccessSetsCookieThenDashboardOpens(t *testing.T) {
	a, _ := newTestAuth(t, time.Hour)
	app := dashboardApp(a)

	res := do(t, app, loginRequest("admin", "s3cret-pass"))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("valid login: want 200, got %d", res.StatusCode)
	}
	cookie := sessionCookie(t, res)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/dashboard" {
		t.Fatalf("cookie must be HttpOnly, SameSite=Strict, Path=/dashboard: %+v", cookie)
	}

	req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	req.AddCookie(cookie)
	res = do(t, app, req)
	if got := body(t, res); res.StatusCode != http.StatusOK || got != "DASHBOARD" {
		t.Fatalf("with session the dashboard must open, got %d %q", res.StatusCode, got)
	}
}

func TestLogin_WrongPasswordIsRefusedWithoutCookie(t *testing.T) {
	a, _ := newTestAuth(t, time.Hour)
	app := dashboardApp(a)

	res := do(t, app, loginRequest("admin", "wrong"))
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: want 401, got %d", res.StatusCode)
	}
	for _, c := range res.Cookies() {
		if c.Name == CookieName && c.Value != "" {
			t.Fatal("failed login must not set a session cookie")
		}
	}
}

func TestLogout_ClearsSession(t *testing.T) {
	a, _ := newTestAuth(t, time.Hour)
	app := dashboardApp(a)

	res := do(t, app, loginRequest("admin", "s3cret-pass"))
	cookie := sessionCookie(t, res)

	req := httptest.NewRequest(http.MethodPost, "/dashboard/logout", nil)
	req.AddCookie(cookie)
	res = do(t, app, req)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("logout: want 200, got %d", res.StatusCode)
	}
	cleared := sessionCookie(t, res)
	if cleared.Value != "" || cleared.Expires.After(time.Now()) {
		t.Fatalf("logout must clear the cookie: %+v", cleared)
	}
}
