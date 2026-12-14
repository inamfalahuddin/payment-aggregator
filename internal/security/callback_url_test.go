package security

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateCallbackURL(t *testing.T) {
	cases := []struct {
		name      string
		url       string
		allowHTTP bool
		wantErr   string // substring; empty means valid
	}{
		{"https public host", "https://merchant.example/cb", false, ""},
		{"http refused in production", "http://merchant.example/cb", false, "must use https"},
		{"http allowed in development", "http://merchant.example/cb", true, ""},
		{"localhost refused", "https://localhost/cb", false, "localhost"},
		{"loopback literal refused", "https://127.0.0.1/cb", false, "non-public"},
		{"private literal refused", "https://10.1.2.3/cb", false, "private address"},
		{"link-local literal refused", "https://169.254.169.254/cb", false, "non-public"},
		{"missing host", "https:///cb", false, "missing hostname"},
		{"too long", "https://merchant.example/" + strings.Repeat("a", 2100), false, "at most 2048"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateCallbackURL(tc.url, tc.allowHTTP)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("want valid, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestNewSSRFSafeClientNoRedirect_ReturnsRedirectUnfollowed(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	// allowPrivate=true because httptest listens on loopback.
	client := NewSSRFSafeClientNoRedirect(5*time.Second, true)
	resp, err := client.Get(redirector.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("redirect must not be followed: want 302, got %d", resp.StatusCode)
	}
}
