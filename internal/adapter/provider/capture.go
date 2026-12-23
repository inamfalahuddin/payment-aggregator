package vendor

import (
	"bytes"
	"io"
	"net/http"
	"sort"
	"time"

	"payment-aggregator/internal/domain"
)

// maxCapturedBody caps how much of a vendor body is kept for the log. The
// vendor's full body still reaches the adapter.
const maxCapturedBody = 1 << 20

// IdleConnTimeout closes vendor connections left idle after a traffic spike. Each one
// holds two goroutines and a socket. Every vendor client uses it for its transport.
const IdleConnTimeout = 30 * time.Second

// CaptureTransport records the raw request and response of each call into the
// domain.VendorHTTPExchange carried by the request context. Calls without a
// recorder in the context pass through unchanged. Vendor clients wrap their
// transport with it.
type CaptureTransport struct {
	Base http.RoundTripper
}

var _ http.RoundTripper = CaptureTransport{}

func (t CaptureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	rec := domain.VendorHTTPExchangeFrom(req.Context())
	if rec == nil {
		return base.RoundTrip(req)
	}

	// The body is read once and put back, so the vendor still gets it.
	var reqBody []byte
	if req.Body != nil && req.Body != http.NoBody {
		b, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		reqBody = b
		req.Body = io.NopCloser(bytes.NewReader(b))
	}
	rec.Method = req.Method
	rec.URL = req.URL.String()
	rec.RequestHeaders = headerPairs(req.Header)
	rec.RequestBody = reqBody

	resp, err := base.RoundTrip(req)
	if err != nil {
		return nil, err
	}

	head, err := io.ReadAll(io.LimitReader(resp.Body, maxCapturedBody))
	if err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	rec.StatusCode = resp.StatusCode
	rec.ResponseHeaders = headerPairs(resp.Header)
	rec.ResponseBody = head

	// Rebuild the body: the captured prefix first, then whatever is left unread.
	original := resp.Body
	resp.Body = readCloser{Reader: io.MultiReader(bytes.NewReader(head), original), Closer: original}
	return resp, nil
}

type readCloser struct {
	io.Reader
	io.Closer
}

// headerPairs copies headers in name order, redacting secret values.
func headerPairs(h http.Header) []domain.HeaderPair {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)

	var out []domain.HeaderPair
	for _, name := range names {
		for _, value := range h[name] {
			if domain.IsSecretHeader(name) {
				value = "[REDACTED]"
			}
			out = append(out, domain.HeaderPair{Name: name, Value: value})
		}
	}
	return out
}
