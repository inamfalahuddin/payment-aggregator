package security

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const maxCallbackURLLength = 2048

// ValidateCallbackURL checks a merchant callback address at creation time. It applies
// the webhook rules and adds length and internal-address checks. DNS names are judged
// again at connect time by the SSRF-safe dialer.
func ValidateCallbackURL(raw string, allowHTTP bool) error {
	if len(raw) > maxCallbackURLLength {
		return fmt.Errorf("callback_url must be at most %d characters", maxCallbackURLLength)
	}
	if err := ValidateWebhookURL(raw, allowHTTP); err != nil {
		return fmt.Errorf("callback_url: %w", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("callback_url: invalid url: %w", err)
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errors.New("callback_url: localhost is not allowed")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if !addr.IsGlobalUnicast() {
			return fmt.Errorf("callback_url: non-public address %s is not allowed", addr)
		}
		for _, prefix := range blockedPrefixes {
			if prefix.Contains(addr) {
				return fmt.Errorf("callback_url: private address %s is not allowed", addr)
			}
		}
	}
	return nil
}

// NewSSRFSafeClientNoRedirect is NewSSRFSafeClient with redirects turned off. A 3xx
// response is returned as is, so it is recorded as a failed attempt instead of being followed.
func NewSSRFSafeClientNoRedirect(timeout time.Duration, allowPrivate bool) *http.Client {
	client := NewSSRFSafeClient(timeout, allowPrivate)
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return client
}
