// Package dashauth protects the monitoring dashboard with a username and password
// from the config file. A successful login sets a signed session cookie that
// expires after session_ttl. The signing key is random per process, so a restart
// signs everyone out.
package dashauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"
)

const (
	CookieName = "pa_dashboard"
	cookiePath = "/dashboard"
	loginPath  = "/dashboard/login"

	// failedLoginDelay slows down password guessing. Every failed attempt waits this long.
	failedLoginDelay = 500 * time.Millisecond
)

// publicAssets are needed by the login page itself, so they are served without a session.
var publicAssets = map[string]bool{
	"/dashboard/app.css":     true,
	"/dashboard/js/login.js": true,
	"/dashboard/js/theme.js": true,
}

// Auth checks dashboard logins and issues session cookies.
type Auth struct {
	userDigest [sha256.Size]byte
	passDigest [sha256.Size]byte
	key        []byte
	ttl        time.Duration
	now        func() time.Time
}

// New returns an Auth for one username and password. The session key is random.
func New(username, password string, sessionTTL time.Duration) (*Auth, error) {
	if username == "" || password == "" {
		return nil, fmt.Errorf("dashboard username and password are required")
	}
	if sessionTTL <= 0 {
		return nil, fmt.Errorf("dashboard session ttl must be positive")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("create session key: %w", err)
	}
	return &Auth{
		userDigest: sha256.Sum256([]byte(username)),
		passDigest: sha256.Sum256([]byte(password)),
		key:        key,
		ttl:        sessionTTL,
		now:        time.Now,
	}, nil
}

// Credentials reports whether the username and password match. The comparison
// takes the same time whether or not the username is right.
func (a *Auth) Credentials(username, password string) bool {
	u := sha256.Sum256([]byte(username))
	p := sha256.Sum256([]byte(password))
	userOK := subtle.ConstantTimeCompare(u[:], a.userDigest[:])
	passOK := subtle.ConstantTimeCompare(p[:], a.passDigest[:])
	return userOK&passOK == 1
}

// issue returns a session token: "<expiry unix>.<signature>".
func (a *Auth) issue() string {
	expiry := strconv.FormatInt(a.now().Add(a.ttl).Unix(), 10)
	return expiry + "." + base64.RawURLEncoding.EncodeToString(a.sign(expiry))
}

// valid reports whether a token was issued by this process and has not expired.
func (a *Auth) valid(token string) bool {
	expiry, sig, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(expiry, 10, 64)
	if err != nil || a.now().Unix() >= exp {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}
	return hmac.Equal(got, a.sign(expiry))
}

func (a *Auth) sign(expiry string) []byte {
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte("dashboard-session|" + expiry))
	return mac.Sum(nil)
}

// Authenticated reports whether the request carries a valid session cookie.
func (a *Auth) Authenticated(c *fiber.Ctx) bool {
	return a.valid(c.Cookies(CookieName))
}

// Login checks the posted username and password and, on success, sets the session cookie.
func (a *Auth) Login(c *fiber.Ctx) error {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Permintaan tidak valid."})
	}
	if !a.Credentials(body.Username, body.Password) {
		log.Warn().Str("dashboard_user", body.Username).Str("remote_ip", c.IP()).Msg("dashboard login failed")
		time.Sleep(failedLoginDelay)
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Username atau password salah."})
	}

	c.Cookie(&fiber.Cookie{
		Name:     CookieName,
		Value:    a.issue(),
		Path:     cookiePath,
		Expires:  a.now().Add(a.ttl),
		HTTPOnly: true,
		Secure:   c.Secure(),
		SameSite: fiber.CookieSameSiteStrictMode,
	})
	return c.JSON(fiber.Map{"ok": true})
}

// Logout clears the session cookie.
func (a *Auth) Logout(c *fiber.Ctx) error {
	c.Cookie(&fiber.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     cookiePath,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HTTPOnly: true,
		Secure:   c.Secure(),
		SameSite: fiber.CookieSameSiteStrictMode,
	})
	return c.JSON(fiber.Map{"ok": true})
}

// Guard lets the request through to next when the session is valid. Otherwise it
// redirects to the login page. The login page's own assets are always allowed.
func (a *Auth) Guard(next fiber.Handler) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if publicAssets[c.Path()] || a.Authenticated(c) {
			return next(c)
		}
		return c.Redirect(loginPath, fiber.StatusFound)
	}
}
