package doku

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// testKey is shared: generating RSA keys is the slow part of these tests.
var testKey = sync.OnceValue(func() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
})

// harness drives the mock over its HTTP handler with a clock the test controls.
type harness struct {
	t     *testing.T
	srv   *Server
	now   time.Time
	token string
	ext   int
}

type reply struct {
	status int
	header http.Header
	body   map[string]any
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, now: time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)}
	h.srv = New(Config{
		ClientID: "MOCK-CLIENT", ClientSecret: "mock-secret", MerchantID: "MOCK-MERCHANT",
		PublicKey: &testKey().PublicKey,
		Now:       func() time.Time { return h.now },
	})
	h.token = h.getToken().body["accessToken"].(string)
	return h
}

func (h *harness) send(method, path, body string, headers map[string]string) reply {
	h.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.srv.ServeHTTP(rec, req)
	out := reply{status: rec.Code, header: rec.Header()}
	if err := json.Unmarshal(rec.Body.Bytes(), &out.body); err != nil {
		h.t.Fatalf("%s %s: response is not JSON: %s", method, path, rec.Body)
	}
	return out
}

func (h *harness) tokenHeaders() map[string]string {
	ts := h.now.In(wib).Format(time.RFC3339)
	digest := sha256.Sum256([]byte("MOCK-CLIENT|" + ts))
	sig, err := rsa.SignPKCS1v15(rand.Reader, testKey(), crypto.SHA256, digest[:])
	if err != nil {
		h.t.Fatal(err)
	}
	return map[string]string{
		"X-CLIENT-KEY": "MOCK-CLIENT", "X-TIMESTAMP": ts,
		"X-SIGNATURE": base64.StdEncoding.EncodeToString(sig),
	}
}

func (h *harness) getToken() reply {
	return h.send("POST", pathToken, `{"grantType":"client_credentials"}`, h.tokenHeaders())
}

// headers returns a valid signed header set with a fresh X-EXTERNAL-ID.
func (h *harness) headers(path, body string) map[string]string {
	h.t.Helper()
	h.ext++
	ts := h.now.In(wib).Format(time.RFC3339)
	sig, err := symmetricSignature("mock-secret", "POST", path, h.token, []byte(body), ts)
	if err != nil {
		h.t.Fatal(err)
	}
	return map[string]string{
		"X-PARTNER-ID": "MOCK-CLIENT", "X-EXTERNAL-ID": strconv.Itoa(h.ext), "X-TIMESTAMP": ts,
		"X-SIGNATURE": sig, "Authorization": "Bearer " + h.token, "CHANNEL-ID": "H2H",
	}
}

func (h *harness) post(path, body string) reply {
	h.t.Helper()
	return h.send("POST", path, body, h.headers(path, body))
}

func (r reply) want(t *testing.T, code, message string) {
	t.Helper()
	if r.body["responseCode"] != code || r.body["responseMessage"] != message {
		t.Fatalf("got %v %v, want %s %s", r.body["responseCode"], r.body["responseMessage"], code, message)
	}
	if got := strconv.Itoa(r.status); got != code[:3] {
		t.Fatalf("HTTP status %s does not match responseCode %s", got, code)
	}
}

// wantKeys checks the exact set of keys, so an extra or missing field fails.
func wantKeys(t *testing.T, obj any, keys string) {
	t.Helper()
	m, ok := obj.(map[string]any)
	if !ok {
		t.Fatalf("not an object: %v", obj)
	}
	got := make([]string, 0, len(m))
	for k := range m {
		got = append(got, k)
	}
	want := strings.Fields(keys)
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("keys = %v\nwant   %v", got, want)
	}
}

const generateBody = `{"partnerReferenceNo":"TX-1","amount":{"value":"15000.00","currency":"IDR"},` +
	`"merchantId":"MOCK-MERCHANT","terminalId":"TERM1","validityPeriod":"PT24H",` +
	`"additionalInfo":{"postalCode":"12345","feeType":"1"}}`
