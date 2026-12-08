package domain

import (
	"fmt"
	"strings"
	"time"
)

// HeaderPair keeps one header as sent, in order, duplicates included.
type HeaderPair struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HTTPExchange is one inbound request and the response it received, as stored
// in http_exchanges. Header values are already redacted when they reach here.
type HTTPExchange struct {
	RequestID             string
	CorrelationID         string
	MerchantID            string
	Method                string
	Path                  string
	RemoteIP              string
	RequestHeaders        []HeaderPair
	RequestBody           []byte
	RequestBodyTruncated  bool
	StatusCode            int
	ResponseHeaders       []HeaderPair
	ResponseBody          []byte
	ResponseBodyTruncated bool
	LatencyMs             float64
	CreatedAt             time.Time
}

// RedactedPlaceholder replaces secret header values in storage and in curl output.
const RedactedPlaceholder = "<REDACTED>"

// curlSkipHeaders are transport headers curl sets itself.
var curlSkipHeaders = map[string]bool{
	"host":              true,
	"content-length":    true,
	"connection":        true,
	"accept-encoding":   true,
	"transfer-encoding": true,
}

// CurlCommand renders the stored request as a curl command against host
// (for example http://localhost:8080). Redacted headers appear as <REDACTED>
// and must be filled in with real credentials before the command will pass auth.
func (e HTTPExchange) CurlCommand(host string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# request_id=%s correlation_id=%s recorded=%s expected_status=%d\n",
		e.RequestID, e.CorrelationID, e.CreatedAt.UTC().Format(time.RFC3339Nano), e.StatusCode)
	if e.RequestBodyTruncated {
		b.WriteString("# WARNING: request body was truncated when stored; this curl is incomplete\n")
	}

	var redacted []string
	for _, h := range e.RequestHeaders {
		if h.Value == "[REDACTED]" {
			redacted = append(redacted, h.Name)
		}
	}
	if len(redacted) > 0 {
		fmt.Fprintf(&b, "# fill in %s before sending\n", strings.Join(redacted, ", "))
	}

	fmt.Fprintf(&b, "curl -sS -i -X %s %s", e.Method, ShellQuote(strings.TrimRight(host, "/")+e.Path))
	for _, h := range e.RequestHeaders {
		if curlSkipHeaders[strings.ToLower(h.Name)] {
			continue
		}
		value := h.Value
		if value == "[REDACTED]" {
			value = RedactedPlaceholder
		}
		fmt.Fprintf(&b, " \\\n  -H %s", ShellQuote(h.Name+": "+value))
	}
	if len(e.RequestBody) > 0 {
		fmt.Fprintf(&b, " \\\n  --data-binary %s", ShellQuote(string(e.RequestBody)))
	}
	b.WriteString("\n")
	return b.String()
}

// CurlOneLine renders one outbound request as a single-line curl command.
// Headers redacted as [REDACTED] appear as <REDACTED> and need the real value
// before the command will pass the vendor's auth.
func CurlOneLine(method, url string, headers []HeaderPair, body []byte) string {
	var b strings.Builder
	fmt.Fprintf(&b, "curl -sS -X %s %s", method, ShellQuote(url))
	for _, h := range headers {
		if curlSkipHeaders[strings.ToLower(h.Name)] {
			continue
		}
		value := h.Value
		if value == "[REDACTED]" {
			value = RedactedPlaceholder
		}
		fmt.Fprintf(&b, " -H %s", ShellQuote(h.Name+": "+value))
	}
	if len(body) > 0 {
		fmt.Fprintf(&b, " --data-binary %s", ShellQuote(string(body)))
	}
	return b.String()
}

// ShellQuote wraps s in single quotes for a POSIX shell.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
