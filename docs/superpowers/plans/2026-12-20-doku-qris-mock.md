# Mock Payment Gateway DOKU (SNAP QRIS) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Aggregator bisa menjalankan alur QRIS DOKU (token, buat QR, cek status, refund, batal) di lokal tanpa kredensial DOKU, dengan path, header, signature, field, dan kode error sesuai dokumentasi DOKU.

**Architecture:** Server HTTP terpisah (`cmd/mock-doku`) yang memakai package `internal/mock/doku`. Adapter `DOKU_QRIS` yang sudah ada tidak diubah; hanya `DOKU_QRIS_BASE_URL` yang diarahkan ke mock. Data disimpan di memori. Endpoint tambahan `/__mock/*` memerankan pelanggan (bayar atau gagal) dan memicu error.

**Tech Stack:** Go 1.23, hanya standard library (`net/http`, `crypto`), Docker Compose, openssl. Tidak ada dependensi baru.

**Spec:** Tidak ada dokumen spec. Acuannya permintaan user pada 2026-12-20 dan dokumentasi DOKU yang dibaca pada tanggal yang sama:
- [QRIS](https://docs.doku.com/developers/accept-payments/direct-api/snap/integration-guide/qris)
- [Token B2B](https://docs.doku.com/developers/accept-payments/direct-api/snap/integration-guide/get-token-api/b2b)
- [Symmetric signature](https://docs.doku.com/developers/get-started-with-doku-api/signature-component/snap/symmetric-signature)
- [HTTP status dan case code](https://docs.doku.com/developers/get-started-with-doku-api/response-code/http-status-and-case-code)
- [Contoh notifikasi SNAP](https://docs.doku.com/developers/get-started-with-doku-api/notification/http-notification-sample-for-snap) (nilai `latestTransactionStatus`)

## Kontrak yang ditiru

| Operasi | Path (semua `POST`) | Field wajib di request | Field di response, selain `responseCode` dan `responseMessage` |
|---|---|---|---|
| Token B2B | `/authorization/v1/access-token/b2b` | `grantType` | `accessToken`, `tokenType`, `expiresIn`, `additionalInfo` |
| Generate | `/snap-adapter/b2b/v1.0/qr/qr-mpm-generate` | `partnerReferenceNo`, `amount`, `merchantId`, `terminalId`, `additionalInfo.postalCode`, `additionalInfo.feeType` | `referenceNo`, `partnerReferenceNo`, `qrContent`, `terminalId`, `additionalInfo{validityPeriod, postalCode, feeType}` |
| Query | `/snap-adapter/b2b/v1.0/qr/qr-mpm-query` | `originalReferenceNo`, `originalPartnerReferenceNo`, `serviceCode` ("47"), `merchantId` | `originalReferenceNo`, `originalPartnerReferenceNo`, `serviceCode`, `latestTransactionStatus`, `transactionStatusDesc`, `paidTime`, `amount`, `feeAmount`, `additionalInfo{approvalCode, convenienceFee, issuerId, issuerName, terminalId, customerName}` |
| Refund | `/snap-adapter/b2b/v1.0/qr/qr-mpm-refund` | `originalPartnerReferenceNo`, `partnerRefundNo`, `refundAmount`, `reason`, `additionalInfo.approvalCode`, `merchantId` | `originalReferenceNo`, `originalPartnerReferenceNo`, `refundNo`, `partnerRefundNo`, `refundAmount`, `refundTime` |
| Cancel | `/snap-adapter/b2b/v1.0/qr/qr-expire` | `partnerReferenceNo`, `referenceNo`, `merchantId` | `partnerReferenceNo`, `referenceNo`, `expiredDate` |

- Signature token: `SHA256withRSA(privateKey, clientId + "|" + X-TIMESTAMP)`.
- Signature QRIS: `HMAC-SHA512(clientSecret, METHOD:path:accessToken:lowerhex(sha256(minify(body))):X-TIMESTAMP)`.
- Header QRIS wajib: `X-PARTNER-ID`, `X-EXTERNAL-ID`, `X-TIMESTAMP`, `X-SIGNATURE`, `Authorization`, `CHANNEL-ID: H2H`.

## Yang tidak dipastikan dokumentasi

Dokumentasi DOKU tidak memuat contoh JSON response untuk QRIS. Nama field di atas berasal dari skemanya, sedangkan **nilai** berikut adalah keputusan plan ini. Cocokkan dengan sandbox DOKU begitu kredensial tersedia.

| Hal | Isi dokumentasi | Yang dipakai mock |
|---|---|---|
| Service code query, cancel, refund | Ditulis `XX` | 51, 77, 78 (penomoran SNAP nasional, bukan dari DOKU). Generate 47 dari `serviceCode` di dokumen. |
| Encoding signature HMAC | Tidak disebut; contohnya berakhiran `==` | Base64, sama dengan adapter |
| Metode signature QRIS | Halaman QRIS: HMAC-SHA512. Halaman asymmetric signature: RSA | HMAC-SHA512, sesuai halaman QRIS |
| Nilai `latestTransactionStatus` | Hanya ada di notifikasi SNAP non-QRIS | 00, 03, 04, 05, 06 |
| QR yang lewat masa berlaku | Tidak disebut | `05 Canceled` |
| `partnerReferenceNo` dipakai dua kali | Ada kode 404/18 "Inconsistent Request", pemicunya tidak dijelaskan | 404/18 |
| Refund lebih dari sekali | Tidak disebut | Boleh sampai total pembayaran, lalu 403/02; `partnerRefundNo` yang sama ditolak 409/00 |
| Body yang bukan JSON | Tidak ada kode untuk operasi ini | 400/01 "Invalid Field Format (body)" |

## Adapter dan field wajib DOKU

Saat plan ini ditulis, adapter belum mengirim `originalReferenceNo` (cek status) dan `additionalInfo.approvalCode` (refund). Adapter sudah diperbaiki: `referenceNo` disimpan di `transaction.inbound.vendor_reference_no`, dan `approvalCode` diambil lewat cek status sebelum refund. Mode lenient di mock karena itu dihapus; mock selalu menolak request yang tidak lengkap.

## Di luar cakupan

- **Notifikasi pembayaran (webhook).** DOKU tidak mendokumentasikan notifikasi QRIS versi SNAP, dan halaman lamanya (non-SNAP) tidak memuat rumus `WORDS`. Adapter juga belum menerima webhook. Status diperbarui worker lewat query.
- **Decode dan Payment QRIS.** Keduanya untuk aplikasi pembayar, tidak dipakai aggregator.

## Global Constraints

- Kompatibel dengan Go 1.23 (versi di `go.mod` dan Dockerfile). Tidak menambah modul di `go.mod`.
- Response hanya berisi field yang ada di dokumentasi. Tes memeriksa himpunan kunci secara persis.
- Tidak ada perubahan di `internal/adapter/` atau migrasi.
- Mock tidak pernah menghubungi DOKU, menolak start bila `APP_ENV=production`, dan hanya dibuka di `127.0.0.1`.
- Kunci mock dibuat di `.mock/` dan tidak di-commit. Jangan memakai isi `secrets/`.
- Komentar kode dan pesan commit berbahasa Inggris, mengikuti repo.

## Review Focus

1. **Signature atas body yang diformat ulang:** spasi antar token tidak berpengaruh, spasi di dalam string berpengaruh. Task 1, `TestSymmetricSignature_IgnoresFormattingButNotStringSpaces`.
2. **`X-EXTERNAL-ID` berulang:** 409 di hari yang sama, boleh lagi esok hari (WIB). Task 3, `TestGenerate_Duplicates`.
3. **Retry setelah 5xx:** panggilan gagal tidak menghabiskan `X-EXTERNAL-ID`. Task 5, `TestScenario_FailsThenRecovers`.
4. **Membayar QR kedaluwarsa:** ditolak, status menjadi `05`. Task 4, `TestQuery_ExpiresByTime`.

---

### Task 1: Kode respons dan signature

**Files:**
- Create: `internal/mock/doku/contract.go`, `internal/mock/doku/signature.go`
- Test: `internal/mock/doku/signature_test.go`

**Interfaces:**
- Produces: konstanta `path*`, `svc*`, `status*`; `apiError{HTTP int; Case, Message string}`; `errFormat(field)`, `errMandatory(field)`; `result`, `amount`; `responseCode(status int, service, caseCode string) string`; `success(service) result`; `writeJSON`, `writeError`; `verifyTokenSignature(pub, clientID, timestamp, signature) bool`; `symmetricSignature(secret, method, path, token string, body []byte, timestamp string) (string, error)`; `ParsePublicKey([]byte) (*rsa.PublicKey, error)`.

- [ ] **Step 1: Tulis tes yang gagal**

`internal/mock/doku/signature_test.go`:

````go
package doku

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"
)

func TestResponseCode(t *testing.T) {
	if got := responseCode(401, svcToken, "00"); got != "4017300" {
		t.Fatalf("responseCode = %s, want 4017300", got)
	}
}

func TestVerifyTokenSignature(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const ts = "2026-12-20T10:00:00+07:00"
	digest := sha256.Sum256([]byte("CLIENT|" + ts))
	raw, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := base64.StdEncoding.EncodeToString(raw)
	if !verifyTokenSignature(&key.PublicKey, "CLIENT", ts, sig) {
		t.Error("valid signature rejected")
	}
	if verifyTokenSignature(&key.PublicKey, "OTHER", ts, sig) {
		t.Error("signature for another client accepted")
	}
	if verifyTokenSignature(&key.PublicKey, "CLIENT", ts, "%%%") {
		t.Error("non-base64 signature accepted")
	}
}

func TestSymmetricSignature_IgnoresFormattingButNotStringSpaces(t *testing.T) {
	sign := func(body string) string {
		s, err := symmetricSignature("secret", "POST", "/p", "tok", []byte(body), "ts")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if sign(`{"a":"x"}`) != sign("{\n  \"a\": \"x\"\n}") {
		t.Error("formatting whitespace must not change the signature")
	}
	if sign(`{"a":"x"}`) == sign(`{"a":"  x"}`) {
		t.Error("spaces inside a string value must change the signature")
	}
	if _, err := symmetricSignature("secret", "POST", "/p", "tok", []byte("{"), "ts"); err == nil {
		t.Error("invalid JSON must return an error")
	}
}

func TestParsePublicKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParsePublicKey(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	if err != nil || !got.Equal(&key.PublicKey) {
		t.Fatalf("ParsePublicKey: %v", err)
	}
	if _, err := ParsePublicKey([]byte("not pem")); err == nil {
		t.Error("non-PEM input must be rejected")
	}
}
````

- [ ] **Step 2: Pastikan tes gagal**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: FAIL, `undefined: responseCode`

- [ ] **Step 3: Implementasi**

`internal/mock/doku/contract.go`:

````go
// Package doku is a stand-in for DOKU's SNAP QRIS API, for local development
// and tests. Paths, field names, limits and error messages follow
// https://docs.doku.com/developers/accept-payments/direct-api/snap/integration-guide/qris
package doku

import (
	"encoding/json"
	"net/http"
	"strconv"
)

const (
	pathToken    = "/authorization/v1/access-token/b2b"
	pathGenerate = "/snap-adapter/b2b/v1.0/qr/qr-mpm-generate"
	pathQuery    = "/snap-adapter/b2b/v1.0/qr/qr-mpm-query"
	pathRefund   = "/snap-adapter/b2b/v1.0/qr/qr-mpm-refund"
	pathExpire   = "/snap-adapter/b2b/v1.0/qr/qr-expire"
)

// Service codes are the two digits in the middle of responseCode. DOKU documents
// 73 (token) and 47 (QRIS). It writes the others as "XX", so 51, 77 and 78 are
// the national SNAP numbers: an assumption, kept in this one place.
const (
	svcToken    = "73"
	svcGenerate = "47"
	svcQuery    = "51"
	svcExpire   = "77"
	svcRefund   = "78"
)

// latestTransactionStatus values from DOKU's SNAP notification page.
const (
	statusSuccess  = "00"
	statusPending  = "03"
	statusRefunded = "04"
	statusCanceled = "05"
	statusFailed   = "06"
)

var statusDesc = map[string]string{
	statusSuccess:  "Success",
	statusPending:  "Pending",
	statusRefunded: "Refunded",
	statusCanceled: "Canceled",
	statusFailed:   "Failed",
}

const (
	msgSuccess      = "Request has been processed successfully"
	msgTokenSuccess = "Successful"
)

// apiError is one row of DOKU's "HTTP status and case code" table.
type apiError struct {
	HTTP    int
	Case    string
	Message string
}

func errFormat(field string) *apiError {
	return &apiError{http.StatusBadRequest, "01", "Invalid Field Format (" + field + ")"}
}

func errMandatory(field string) *apiError {
	return &apiError{http.StatusBadRequest, "02", "Invalid Mandatory Field (" + field + ")"}
}

var (
	errSignature      = &apiError{http.StatusUnauthorized, "00", "Unauthorized . Signature Not Match"}
	errUnknownClient  = &apiError{http.StatusUnauthorized, "00", "Unauthorized . Unknown Client"}
	errAccessToken    = &apiError{http.StatusUnauthorized, "01", "Access Token Invalid (B2B)"}
	errNotPermitted   = &apiError{http.StatusForbidden, "15", "Transaction Not Permitted"}
	errAmountLimit    = &apiError{http.StatusForbidden, "02", "Exceeds Transaction Amount Limit"}
	errTxNotFound     = &apiError{http.StatusNotFound, "01", "Transaction Not Found"}
	errQRNotFound     = &apiError{http.StatusNotFound, "01", "QR Transaction Not Found"}
	errMerchant       = &apiError{http.StatusNotFound, "08", "Invalid Merchant"}
	errInconsistent   = &apiError{http.StatusNotFound, "18", "Inconsistent Request"}
	errConflict       = &apiError{http.StatusConflict, "00", "Conflict"}
	errQRExpired      = &apiError{http.StatusBadRequest, "00", "QR is Expired"}
	errTokenClient    = &apiError{http.StatusUnauthorized, "00", "Unauthorized. Unknown Client"}
	errTokenSignature = &apiError{http.StatusUnauthorized, "00", "Unauthorized. Signature"}
)

type result struct {
	ResponseCode    string `json:"responseCode"`
	ResponseMessage string `json:"responseMessage"`
}

type amount struct {
	Value    string `json:"value"`
	Currency string `json:"currency"`
}

// responseCode is HTTP status (3) + service code (2) + case code (2).
func responseCode(status int, service, caseCode string) string {
	return strconv.Itoa(status) + service + caseCode
}

func success(service string) result {
	return result{responseCode(http.StatusOK, service, "00"), msgSuccess}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, service string, e *apiError) {
	writeJSON(w, e.HTTP, result{responseCode(e.HTTP, service, e.Case), e.Message})
}
````

`internal/mock/doku/signature.go`:

````go
package doku

import (
	"bytes"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strings"
)

// verifyTokenSignature checks SHA256withRSA(privateKey, clientID|timestamp).
func verifyTokenSignature(pub *rsa.PublicKey, clientID, timestamp, signature string) bool {
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	digest := sha256.Sum256([]byte(clientID + "|" + timestamp))
	return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig) == nil
}

// symmetricSignature is HMAC-SHA512(clientSecret, stringToSign), base64, where
// stringToSign = METHOD:path:accessToken:lowerhex(sha256(minify(body))):timestamp.
// DOKU does not name the output encoding; its sample value is base64.
func symmetricSignature(secret, method, path, token string, body []byte, timestamp string) (string, error) {
	var minified bytes.Buffer
	if err := json.Compact(&minified, body); err != nil {
		return "", err
	}
	sum := sha256.Sum256(minified.Bytes())
	toSign := strings.Join([]string{method, path, token, hex.EncodeToString(sum[:]), timestamp}, ":")
	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write([]byte(toSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// ParsePublicKey reads the PEM public key the merchant would register with DOKU.
func ParsePublicKey(data []byte) (*rsa.PublicKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("public key: no PEM block found")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := key.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("public key: not RSA")
	}
	return pub, nil
}
````

- [ ] **Step 4: Pastikan tes lolos**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/mock/doku
git commit -m "feat(mock): add DOKU QRIS response codes and signatures"
```

---

### Task 2: Isi QR dan masa berlaku

**Files:**
- Create: `internal/mock/doku/qr.go`, `internal/mock/doku/validity.go`
- Test: `internal/mock/doku/qr_test.go`

**Interfaces:**
- Produces: `buildQRContent(referenceNo, terminalID, postalCode, amountValue string) string`; `defaultValidity = "P30D"`; `parseValidity(value string, now time.Time) (time.Time, error)`.

- [ ] **Step 1: Tulis tes yang gagal**

`internal/mock/doku/qr_test.go`:

````go
package doku

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCRC16_StandardCheckValue(t *testing.T) {
	if got := crc16("123456789"); got != 0x29B1 {
		t.Fatalf("crc16 = %04X, want 29B1", got)
	}
}

func TestBuildQRContent(t *testing.T) {
	qr := buildQRContent("20261220100000000001", "TERM1", "12345", "15000.00")
	if !strings.HasPrefix(qr, "000201010212") {
		t.Errorf("not a dynamic EMV QR: %s", qr)
	}
	for _, want := range []string{"5303360", "540815000.00", "ID.DOKU.MOCK"} {
		if !strings.Contains(qr, want) {
			t.Errorf("%q missing from %s", want, qr)
		}
	}
	body, crc := qr[:len(qr)-4], qr[len(qr)-4:]
	if want := fmt.Sprintf("%04X", crc16(body)); crc != want {
		t.Errorf("crc = %s, want %s", crc, want)
	}
	if len(qr) > 512 {
		t.Errorf("length %d exceeds DOKU's 512 limit", len(qr))
	}
}

func TestParseValidity(t *testing.T) {
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	ok := map[string]time.Time{
		"PT24H":                     now.Add(24 * time.Hour),
		"P30D":                      now.Add(720 * time.Hour),
		"P1DT2H3M4S":                now.Add(26*time.Hour + 3*time.Minute + 4*time.Second),
		"2026-12-20T11:00:00+07:00": now.Add(time.Hour),
	}
	for in, want := range ok {
		if got, err := parseValidity(in, now); err != nil || !got.Equal(want) {
			t.Errorf("%s -> %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "P", "PT", "PT0S", "24H", "2020-01-01T00:00:00Z"} {
		if _, err := parseValidity(in, now); err == nil {
			t.Errorf("%q must be rejected", in)
		}
	}
}
````

- [ ] **Step 2: Pastikan tes gagal**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: FAIL, `undefined: crc16`

- [ ] **Step 3: Implementasi**

`internal/mock/doku/qr.go`:

````go
package doku

import "fmt"

// tlv encodes one EMV tag: id, two-digit length, value. Values longer than 99
// are cut, because the length field holds two digits.
func tlv(id, value string) string {
	if len(value) > 99 {
		value = value[:99]
	}
	return fmt.Sprintf("%s%02d%s", id, len(value), value)
}

// crc16 is CRC-16/CCITT-FALSE, the checksum EMV QR codes end with.
func crc16(data string) uint16 {
	crc := uint16(0xFFFF)
	for i := 0; i < len(data); i++ {
		crc ^= uint16(data[i]) << 8
		for b := 0; b < 8; b++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// buildQRContent returns a well-formed dynamic EMV QR. The acquirer id is
// ID.DOKU.MOCK, which no real wallet can route, so it can never take money.
func buildQRContent(referenceNo, terminalID, postalCode, amountValue string) string {
	s := tlv("00", "01") + // payload format
		tlv("01", "12") + // dynamic QR
		tlv("26", tlv("00", "ID.DOKU.MOCK")+tlv("01", referenceNo)) +
		tlv("52", "5999") + // merchant category
		tlv("53", "360") + // IDR
		tlv("54", amountValue) +
		tlv("58", "ID") +
		tlv("59", "MOCK DOKU MERCHANT") +
		tlv("60", "JAKARTA") +
		tlv("61", postalCode) +
		tlv("62", tlv("07", terminalID)) +
		"6304"
	return s + fmt.Sprintf("%04X", crc16(s))
}
````

`internal/mock/doku/validity.go`:

````go
package doku

import (
	"errors"
	"regexp"
	"strconv"
	"time"
)

const defaultValidity = "P30D" // DOKU: 30 days when validityPeriod is not sent

var durationPattern = regexp.MustCompile(`^P(?:(\d{1,4})D)?(?:T(?:(\d{1,5})H)?(?:(\d{1,6})M)?(?:(\d{1,7})S)?)?$`)

// parseValidity turns an ISO 8601 duration (PT24H) or date-time into the moment
// the QR expires. DOKU says only "ISO 8601 Format", so both are accepted.
func parseValidity(value string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		if !t.After(now) {
			return time.Time{}, errors.New("validityPeriod is in the past")
		}
		return t, nil
	}
	m := durationPattern.FindStringSubmatch(value)
	if m == nil {
		return time.Time{}, errors.New("validityPeriod is not ISO 8601")
	}
	var total time.Duration
	for i, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second} {
		if m[i+1] != "" {
			n, _ := strconv.Atoi(m[i+1]) // digits only, bounded by the pattern
			total += time.Duration(n) * unit
		}
	}
	if total <= 0 {
		return time.Time{}, errors.New("validityPeriod is empty")
	}
	return now.Add(total), nil
}
````

- [ ] **Step 4: Pastikan tes lolos**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/mock/doku
git commit -m "feat(mock): build EMV QR content for DOKU QRIS"
```

---

### Task 3: Token B2B dan Generate QRIS

**Files:**
- Create: `internal/mock/doku/validate.go`, `server.go`, `token.go`, `generate.go` (folder yang sama)
- Test: `internal/mock/doku/helper_test.go`, `internal/mock/doku/generate_test.go`

**Interfaces:**
- Consumes: semua dari Task 1 dan 2.
- Produces: `Config{ClientID, ClientSecret, MerchantID string; PublicKey *rsa.PublicKey; Now func() time.Time; Logf func(string, ...any)}`; `New(Config) *Server` (sebuah `http.Handler`); `transaction`; `rule`, `fields`; `operation func(f fields, now time.Time) (any, *apiError)`; `(*Server).handle(path, service string, rules []rule, op operation)`; `(*Server).nextRef(now) string` (dipanggil saat `s.mu` terkunci); `formatTime(t) string`. Helper tes: `newHarness(t, lenient)`, `h.post(path, body)`, `h.send(method, path, body, headers)`, `reply.want(t, code, message)`, `wantKeys(t, obj, "a b c")`, `generateBody`.

- [ ] **Step 1: Tulis tes yang gagal**

`internal/mock/doku/helper_test.go`:

````go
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
	logs  []string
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
		Now:  func() time.Time { return h.now },
		Logf: func(f string, a ...any) { h.logs = append(h.logs, f) },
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
````

`internal/mock/doku/generate_test.go`:

````go
package doku

import (
	"strings"
	"testing"
	"time"
)

func TestToken_Contract(t *testing.T) {
	h := newHarness(t)
	r := h.getToken()
	r.want(t, "2007300", "Successful")
	wantKeys(t, r.body, "responseCode responseMessage accessToken tokenType expiresIn additionalInfo")
	if r.body["tokenType"] != "Bearer" || r.body["expiresIn"] != float64(900) {
		t.Errorf("token body = %v", r.body)
	}
	if r.header.Get("X-CLIENT-KEY") != "MOCK-CLIENT" || r.header.Get("X-TIMESTAMP") == "" {
		t.Errorf("response headers = %v", r.header)
	}
}

func TestToken_Rejections(t *testing.T) {
	h := newHarness(t)
	const body = `{"grantType":"client_credentials"}`
	cases := []struct{ header, value, message string }{
		{"X-CLIENT-KEY", "OTHER", "Unauthorized. Unknown Client"},
		{"X-TIMESTAMP", "yesterday", "Unauthorized. Unknown Client"},
		{"X-SIGNATURE", "AAAA", "Unauthorized. Signature"},
	}
	for _, c := range cases {
		hd := h.tokenHeaders()
		hd[c.header] = c.value
		h.send("POST", pathToken, body, hd).want(t, "4017300", c.message)
	}
	h.send("POST", pathToken, `{}`, h.tokenHeaders()).want(t, "4007302", "Invalid Mandatory Field (grantType)")
}

func TestGenerate_Contract(t *testing.T) {
	h := newHarness(t)
	r := h.post(pathGenerate, generateBody)
	r.want(t, "2004700", "Request has been processed successfully")
	wantKeys(t, r.body, "responseCode responseMessage referenceNo partnerReferenceNo qrContent terminalId additionalInfo")
	wantKeys(t, r.body["additionalInfo"], "validityPeriod postalCode feeType")
	if r.body["partnerReferenceNo"] != "TX-1" || r.body["terminalId"] != "TERM1" {
		t.Errorf("request values not echoed: %v", r.body)
	}
}

func TestGenerate_FieldValidation(t *testing.T) {
	h := newHarness(t)
	cases := []struct{ old, new, code, message string }{
		{`"partnerReferenceNo":"TX-1",`, ``, "4004702", "Invalid Mandatory Field (partnerReferenceNo)"},
		{`"TX-1"`, `"` + strings.Repeat("x", 65) + `"`, "4004701", "Invalid Field Format (partnerReferenceNo)"},
		{`"15000.00"`, `"15000"`, "4004701", "Invalid Field Format (amount.value)"},
		{`"15000.00"`, `15000`, "4004701", "Invalid Field Format (amount.value)"},
		{`"IDR"`, `"USD"`, "4004701", "Invalid Field Format (amount.currency)"},
		{`"TERM1"`, `"T1"`, "4004701", "Invalid Field Format (terminalId)"},
		{`"PT24H"`, `"24 hours"`, "4004701", "Invalid Field Format (validityPeriod)"},
		{`"12345"`, `"123456"`, "4004701", "Invalid Field Format (additionalInfo.postalCode)"},
		{`"feeType":"1"`, `"feeType":"2"`, "4004701", "Invalid Field Format (additionalInfo.feeType)"},
		{`"MOCK-MERCHANT"`, `"OTHER"`, "4044708", "Invalid Merchant"},
	}
	for _, c := range cases {
		body := strings.Replace(generateBody, c.old, c.new, 1)
		h.post(pathGenerate, body).want(t, c.code, c.message)
	}
}

func TestGenerate_HeaderChecks(t *testing.T) {
	h := newHarness(t)
	cases := []struct{ header, value, code, message string }{
		{"X-PARTNER-ID", "", "4004702", "Invalid Mandatory Field (X-PARTNER-ID)"},
		{"X-EXTERNAL-ID", "abc", "4004701", "Invalid Field Format (X-EXTERNAL-ID)"},
		{"CHANNEL-ID", "WEB", "4004701", "Invalid Field Format (CHANNEL-ID)"},
		{"X-TIMESTAMP", "now", "4004701", "Invalid Field Format (X-TIMESTAMP)"},
		{"X-PARTNER-ID", "OTHER", "4014700", "Unauthorized . Unknown Client"},
		{"Authorization", "Bearer nope", "4014701", "Access Token Invalid (B2B)"},
		{"X-SIGNATURE", "nope", "4014700", "Unauthorized . Signature Not Match"},
	}
	for _, c := range cases {
		hd := h.headers(pathGenerate, generateBody)
		hd[c.header] = c.value
		h.send("POST", pathGenerate, generateBody, hd).want(t, c.code, c.message)
	}
}

func TestGenerate_ExpiredToken(t *testing.T) {
	h := newHarness(t)
	h.now = h.now.Add(tokenTTL)
	h.post(pathGenerate, generateBody).want(t, "4014701", "Access Token Invalid (B2B)")
}

func TestGenerate_Duplicates(t *testing.T) {
	h := newHarness(t)
	hd := h.headers(pathGenerate, generateBody)
	h.send("POST", pathGenerate, generateBody, hd).want(t, "2004700", msgSuccess)
	// Same X-EXTERNAL-ID on the same day.
	h.send("POST", pathGenerate, generateBody, hd).want(t, "4094700", "Conflict")
	// New X-EXTERNAL-ID, but the partnerReferenceNo is taken.
	h.post(pathGenerate, generateBody).want(t, "4044718", "Inconsistent Request")
	// The next day the same X-EXTERNAL-ID may be used again.
	h.now = h.now.Add(24 * time.Hour)
	h.token = h.getToken().body["accessToken"].(string)
	body := strings.Replace(generateBody, "TX-1", "TX-2", 1)
	next := h.headers(pathGenerate, body)
	next["X-EXTERNAL-ID"] = hd["X-EXTERNAL-ID"]
	h.send("POST", pathGenerate, body, next).want(t, "2004700", msgSuccess)
}
````

- [ ] **Step 2: Pastikan tes gagal**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: FAIL, `undefined: Server`

- [ ] **Step 3: Implementasi**

`internal/mock/doku/validate.go`:

````go
package doku

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	amountPattern       = regexp.MustCompile(`^\d{1,16}\.00$`)
	numericPattern      = regexp.MustCompile(`^\d+$`)
	alphanumericPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	currencyPattern     = regexp.MustCompile(`^IDR$`)
	feeTypePattern      = regexp.MustCompile(`^1$`)
	serviceCodePattern  = regexp.MustCompile(`^47$`)
)

// rule describes one request field. Every field in DOKU's QRIS schemas is a
// string; a dot in name reads a nested object.
type rule struct {
	name     string
	required bool
	min, max int // characters; 0 means no limit
	pattern  *regexp.Regexp
}

// fields holds the validated values, keyed by rule name.
type fields map[string]string

// validate checks body against rules, in order, and returns the first failure.
func validate(body []byte, rules []rule) (fields, *apiError) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil || root == nil {
		return nil, errFormat("body")
	}
	out := fields{}
	for _, r := range rules {
		value, present, isString := lookup(root, r.name)
		if present && !isString {
			return nil, errFormat(r.name)
		}
		if value == "" {
			if !r.required {
				continue
			}
			return nil, errMandatory(r.name)
		}
		n := utf8.RuneCountInString(value)
		if n < r.min || (r.max > 0 && n > r.max) || (r.pattern != nil && !r.pattern.MatchString(value)) {
			return nil, errFormat(r.name)
		}
		out[r.name] = value
	}
	return out, nil
}

// lookup reads a dotted name. A null or absent value is not present.
func lookup(root map[string]any, name string) (value string, present, isString bool) {
	var cur any = root
	for _, key := range strings.Split(name, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return "", true, false
		}
		if cur = obj[key]; cur == nil {
			return "", false, false
		}
	}
	s, ok := cur.(string)
	return s, true, ok
}
````

`internal/mock/doku/server.go`:

````go
package doku

import (
	"crypto/hmac"
	"crypto/rsa"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxBody  = 1 << 20
	tokenTTL = 900 * time.Second
)

var wib = time.FixedZone("WIB", 7*60*60)

// Config is the merchant account the mock knows about.
type Config struct {
	ClientID     string
	ClientSecret string
	MerchantID   string
	PublicKey    *rsa.PublicKey
	Now     func() time.Time
	Logf    func(format string, args ...any)
}

type transaction struct {
	PartnerReferenceNo string    `json:"partnerReferenceNo"`
	ReferenceNo        string    `json:"referenceNo"`
	Amount             amount    `json:"amount"`
	TerminalID         string    `json:"terminalId"`
	QRContent          string    `json:"qrContent"`
	Status             string    `json:"latestTransactionStatus"`
	ApprovalCode       string    `json:"approvalCode"`
	Refunded           int64     `json:"refundedAmount"`
	ExpiresAt          time.Time `json:"expiresAt"`
	PaidAt             time.Time `json:"paidAt"`
	refundNos          map[string]bool
}

// Server is the mock. All state is in memory and is lost on restart.
type Server struct {
	cfg Config
	mux *http.ServeMux

	mu          sync.Mutex
	seq         int
	tokens      map[string]time.Time // access token -> expiry
	externalIDs map[string]bool      // "yyyy-mm-dd|X-EXTERNAL-ID"
	txs         map[string]*transaction
}

func New(cfg Config) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	s := &Server{
		cfg:         cfg,
		mux:         http.NewServeMux(),
		tokens:      map[string]time.Time{},
		externalIDs: map[string]bool{},
		txs:         map[string]*transaction{},
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func (s *Server) routes() {
	s.mux.HandleFunc("POST "+pathToken, s.handleToken)
	s.handle(pathGenerate, svcGenerate, generateRules, s.generate)
}

// operation runs with s.mu held, after the request has been authenticated and
// validated. It returns the success body or an error.
type operation func(f fields, now time.Time) (any, *apiError)

// handle mounts one QRIS endpoint behind the checks they all share.
func (s *Server) handle(path, service string, rules []rule, op operation) {
	s.mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeError(w, service, errFormat("body"))
			return
		}
		if apiErr := s.authenticate(r, body); apiErr != nil {
			s.cfg.Logf("%s rejected: %s", path, apiErr.Message)
			writeError(w, service, apiErr)
			return
		}
		f, apiErr := validate(body, rules)
		if apiErr != nil {
			s.cfg.Logf("%s rejected: %s", path, apiErr.Message)
			writeError(w, service, apiErr)
			return
		}

		s.mu.Lock()
		defer s.mu.Unlock()
		now := s.cfg.Now()
		key := now.In(wib).Format(time.DateOnly) + "|" + r.Header.Get("X-EXTERNAL-ID")
		if s.externalIDs[key] {
			writeError(w, service, errConflict)
			return
		}
		s.externalIDs[key] = true
		resp, apiErr := op(f, now)
		if apiErr != nil {
			writeError(w, service, apiErr)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
}

// authenticate checks the SNAP headers, the bearer token and X-SIGNATURE.
func (s *Server) authenticate(r *http.Request, body []byte) *apiError {
	for _, h := range []string{"X-PARTNER-ID", "X-EXTERNAL-ID", "X-TIMESTAMP", "X-SIGNATURE", "Authorization", "CHANNEL-ID"} {
		if r.Header.Get(h) == "" {
			return errMandatory(h)
		}
	}
	if !numericPattern.MatchString(r.Header.Get("X-EXTERNAL-ID")) {
		return errFormat("X-EXTERNAL-ID")
	}
	if r.Header.Get("CHANNEL-ID") != "H2H" {
		return errFormat("CHANNEL-ID")
	}
	ts := r.Header.Get("X-TIMESTAMP")
	if _, err := time.Parse(time.RFC3339, ts); err != nil {
		return errFormat("X-TIMESTAMP")
	}
	if r.Header.Get("X-PARTNER-ID") != s.cfg.ClientID {
		return errUnknownClient
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !s.tokenValid(token) {
		return errAccessToken
	}
	want, err := symmetricSignature(s.cfg.ClientSecret, r.Method, r.URL.Path, token, body, ts)
	if err != nil {
		return errFormat("body")
	}
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("X-SIGNATURE"))) {
		return errSignature
	}
	return nil
}

func (s *Server) tokenValid(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	expiry, ok := s.tokens[token]
	return ok && s.cfg.Now().Before(expiry)
}

// nextRef returns a unique 20-digit reference. Call it with s.mu held.
func (s *Server) nextRef(now time.Time) string {
	s.seq++
	return fmt.Sprintf("%s%06d", now.In(wib).Format("20060102150405"), s.seq%1000000)
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(wib).Format(time.RFC3339)
}
````

`internal/mock/doku/token.go`:

````go
package doku

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

type tokenResponse struct {
	result
	AccessToken    string `json:"accessToken"`
	TokenType      string `json:"tokenType"`
	ExpiresIn      int    `json:"expiresIn"` // DOKU's example is the number 900
	AdditionalInfo string `json:"additionalInfo"`
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	clientID, ts := r.Header.Get("X-CLIENT-KEY"), r.Header.Get("X-TIMESTAMP")
	// DOKU answers an invalid timestamp and an unknown client the same way.
	if _, err := time.Parse(time.RFC3339, ts); err != nil || clientID != s.cfg.ClientID {
		writeError(w, svcToken, errTokenClient)
		return
	}
	if !verifyTokenSignature(s.cfg.PublicKey, clientID, ts, r.Header.Get("X-SIGNATURE")) {
		writeError(w, svcToken, errTokenSignature)
		return
	}
	var req struct {
		GrantType string `json:"grantType"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || json.Unmarshal(body, &req) != nil {
		writeError(w, svcToken, errFormat("body"))
		return
	}
	if req.GrantType == "" {
		writeError(w, svcToken, errMandatory("grantType"))
		return
	}
	if req.GrantType != "client_credentials" {
		writeError(w, svcToken, errFormat("grantType"))
		return
	}

	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := hex.EncodeToString(raw)
	now := s.cfg.Now()
	s.mu.Lock()
	s.tokens[token] = now.Add(tokenTTL)
	s.mu.Unlock()

	w.Header().Set("X-CLIENT-KEY", clientID)
	w.Header().Set("X-TIMESTAMP", formatTime(now))
	writeJSON(w, http.StatusOK, tokenResponse{
		result:      result{responseCode(http.StatusOK, svcToken, "00"), msgTokenSuccess},
		AccessToken: token,
		TokenType:   "Bearer",
		ExpiresIn:   int(tokenTTL / time.Second),
	})
}
````

`internal/mock/doku/generate.go`:

````go
package doku

import "time"

var generateRules = []rule{
	{name: "partnerReferenceNo", required: true, max: 64},
	{name: "amount.value", required: true, pattern: amountPattern},
	{name: "amount.currency", required: true, pattern: currencyPattern},
	{name: "merchantId", required: true, max: 64},
	{name: "terminalId", required: true, min: 3, max: 16, pattern: alphanumericPattern},
	{name: "validityPeriod"},
	{name: "additionalInfo.postalCode", required: true, max: 5, pattern: numericPattern},
	{name: "additionalInfo.feeType", required: true, pattern: feeTypePattern},
}

type generateResponse struct {
	result
	ReferenceNo        string       `json:"referenceNo"`
	PartnerReferenceNo string       `json:"partnerReferenceNo"`
	QRContent          string       `json:"qrContent"`
	TerminalID         string       `json:"terminalId"`
	AdditionalInfo     generateInfo `json:"additionalInfo"`
}

type generateInfo struct {
	ValidityPeriod string `json:"validityPeriod"`
	PostalCode     string `json:"postalCode"`
	FeeType        string `json:"feeType"`
}

func (s *Server) generate(f fields, now time.Time) (any, *apiError) {
	if f["merchantId"] != s.cfg.MerchantID {
		return nil, errMerchant
	}
	validity := f["validityPeriod"]
	if validity == "" {
		validity = defaultValidity
	}
	expiresAt, err := parseValidity(validity, now)
	if err != nil {
		return nil, errFormat("validityPeriod")
	}
	partnerRef := f["partnerReferenceNo"]
	if _, exists := s.txs[partnerRef]; exists {
		return nil, errInconsistent
	}

	ref := s.nextRef(now)
	tx := &transaction{
		PartnerReferenceNo: partnerRef,
		ReferenceNo:        ref,
		Amount:             amount{f["amount.value"], f["amount.currency"]},
		TerminalID:         f["terminalId"],
		QRContent:          buildQRContent(ref, f["terminalId"], f["additionalInfo.postalCode"], f["amount.value"]),
		Status:             statusPending,
		ExpiresAt:          expiresAt,
	}
	s.txs[partnerRef] = tx
	return generateResponse{
		result:             success(svcGenerate),
		ReferenceNo:        ref,
		PartnerReferenceNo: partnerRef,
		QRContent:          tx.QRContent,
		TerminalID:         tx.TerminalID,
		AdditionalInfo: generateInfo{
			ValidityPeriod: validity,
			PostalCode:     f["additionalInfo.postalCode"],
			FeeType:        f["additionalInfo.feeType"],
		},
	}, nil
}
````

- [ ] **Step 4: Pastikan tes lolos**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/mock/doku
git commit -m "feat(mock): serve DOKU B2B token and QRIS generate"
```

---

### Task 4: Query, Refund, Cancel, dan simulasi pembayaran

**Files:**
- Create: `internal/mock/doku/query.go`, `refund.go`, `expire.go`, `control.go` (folder yang sama)
- Modify: `internal/mock/doku/server.go`, fungsi `routes`
- Test: `internal/mock/doku/lifecycle_test.go`

**Interfaces:**
- Consumes: `handle`, `nextRef`, `formatTime`, `transaction` dari Task 3.
- Produces: `(*Server).find(merchantID, partnerRef, ref string, now time.Time) *transaction`; `controlRoutes()`; endpoint `GET /__mock/health`, `GET /__mock/qris/{ref}`, `POST /__mock/qris/{ref}/pay`, `POST /__mock/qris/{ref}/fail`.

- [ ] **Step 1: Tulis tes yang gagal**

`internal/mock/doku/lifecycle_test.go`:

````go
package doku

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// create generates TX-1 and returns DOKU's referenceNo.
func (h *harness) create() string {
	h.t.Helper()
	r := h.post(pathGenerate, generateBody)
	r.want(h.t, "2004700", msgSuccess)
	return r.body["referenceNo"].(string)
}

// pay marks TX-1 as paid and returns its approvalCode.
func (h *harness) pay() string {
	h.t.Helper()
	r := h.send("POST", "/__mock/qris/TX-1/pay", "", nil)
	if r.status != 200 {
		h.t.Fatalf("pay: %d %v", r.status, r.body)
	}
	return r.body["approvalCode"].(string)
}

func queryBody(ref string) string {
	return fmt.Sprintf(`{"originalReferenceNo":"%s","originalPartnerReferenceNo":"TX-1","serviceCode":"47","merchantId":"MOCK-MERCHANT"}`, ref)
}

func refundBody(value, approval string) string {
	return fmt.Sprintf(`{"originalPartnerReferenceNo":"TX-1","partnerRefundNo":"R-1","merchantId":"MOCK-MERCHANT",`+
		`"refundAmount":{"value":"%s","currency":"IDR"},"reason":"test","additionalInfo":{"approvalCode":"%s"}}`, value, approval)
}

func expireBody(ref string) string {
	return fmt.Sprintf(`{"partnerReferenceNo":"TX-1","referenceNo":"%s","merchantId":"MOCK-MERCHANT"}`, ref)
}

func (h *harness) wantStatus(ref, status, desc string) reply {
	h.t.Helper()
	r := h.post(pathQuery, queryBody(ref))
	r.want(h.t, "2005100", msgSuccess)
	if r.body["latestTransactionStatus"] != status || r.body["transactionStatusDesc"] != desc {
		h.t.Fatalf("status = %v %v, want %s %s", r.body["latestTransactionStatus"], r.body["transactionStatusDesc"], status, desc)
	}
	return r
}

func TestQuery_ContractPendingThenPaid(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	r := h.wantStatus(ref, "03", "Pending")
	wantKeys(t, r.body, "responseCode responseMessage originalReferenceNo originalPartnerReferenceNo serviceCode "+
		"latestTransactionStatus transactionStatusDesc paidTime amount feeAmount additionalInfo")
	wantKeys(t, r.body["amount"], "value currency")
	wantKeys(t, r.body["feeAmount"], "value currency")
	wantKeys(t, r.body["additionalInfo"], "approvalCode convenienceFee issuerId issuerName terminalId customerName")

	approval := h.pay()
	r = h.wantStatus(ref, "00", "Success")
	if r.body["paidTime"] != "2026-12-20T10:00:00+07:00" {
		t.Errorf("paidTime = %v", r.body["paidTime"])
	}
	if got := r.body["additionalInfo"].(map[string]any)["approvalCode"]; got != approval {
		t.Errorf("approvalCode = %v, want %s", got, approval)
	}
}

func TestQuery_Rejections(t *testing.T) {
	h := newHarness(t)
	h.post(pathQuery, queryBody("1")).want(t, "4045101", "Transaction Not Found")
	h.create()
	h.post(pathQuery, queryBody("1")).want(t, "4045101", "Transaction Not Found")
	h.post(pathQuery, queryBody("")).want(t, "4005102", "Invalid Mandatory Field (originalReferenceNo)")
}

func TestQuery_ExpiresByTime(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	h.now = h.now.Add(24 * time.Hour)
	h.token = h.getToken().body["accessToken"].(string)
	h.wantStatus(ref, "05", "Canceled")
	if r := h.send("POST", "/__mock/qris/TX-1/pay", "", nil); r.status != 409 {
		t.Errorf("paying an expired QR: %d, want 409", r.status)
	}
}

func TestQuery_FailedPayment(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	h.send("POST", "/__mock/qris/TX-1/fail", "", nil)
	h.wantStatus(ref, "06", "Failed")
}

func TestRefund_Contract(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	h.post(pathRefund, refundBody("15000.00", "x")).want(t, "4037815", "Transaction Not Permitted")
	approval := h.pay()
	h.post(pathRefund, refundBody("15000.00", "")).want(t, "4007802", "Invalid Mandatory Field (additionalInfo.approvalCode)")
	h.post(pathRefund, refundBody("15000.00", "wrong")).want(t, "4007801", "Invalid Field Format (additionalInfo.approvalCode)")
	h.post(pathRefund, refundBody("0.00", approval)).want(t, "4007801", "Invalid Field Format (refundAmount.value)")
	h.post(pathRefund, refundBody("15001.00", approval)).want(t, "4037802", "Exceeds Transaction Amount Limit")

	r := h.post(pathRefund, refundBody("5000.00", approval))
	r.want(t, "2007800", msgSuccess)
	wantKeys(t, r.body, "responseCode responseMessage originalReferenceNo originalPartnerReferenceNo refundNo partnerRefundNo refundAmount refundTime")
	h.wantStatus(ref, "04", "Refunded")
	// The same partnerRefundNo is a duplicate; a new one may refund what is left.
	h.post(pathRefund, refundBody("5000.00", approval)).want(t, "4097800", "Conflict")
	second := strings.Replace(refundBody("10001.00", approval), "R-1", "R-2", 1)
	h.post(pathRefund, second).want(t, "4037802", "Exceeds Transaction Amount Limit")
	h.post(pathRefund, strings.Replace(second, "10001.00", "10000.00", 1)).want(t, "2007800", msgSuccess)
}

func TestExpire_Contract(t *testing.T) {
	h := newHarness(t)
	h.post(pathExpire, expireBody("1")).want(t, "4047701", "QR Transaction Not Found")
	ref := h.create()
	r := h.post(pathExpire, expireBody(ref))
	r.want(t, "2007700", msgSuccess)
	wantKeys(t, r.body, "responseCode responseMessage partnerReferenceNo referenceNo expiredDate")
	h.wantStatus(ref, "05", "Canceled")
	h.post(pathExpire, expireBody(ref)).want(t, "4007700", "QR is Expired")
}

func TestExpire_PaidIsNotPermitted(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	h.pay()
	h.post(pathExpire, expireBody(ref)).want(t, "4037715", "Transaction Not Permitted")
}
````

- [ ] **Step 2: Pastikan tes gagal**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: FAIL, endpoint query menjawab 404 yang bukan JSON

- [ ] **Step 3: Implementasi**

`internal/mock/doku/query.go`:

````go
package doku

import "time"

var queryRules = []rule{
	{name: "originalReferenceNo", required: true, max: 64},
	{name: "originalPartnerReferenceNo", required: true, max: 64},
	{name: "serviceCode", required: true, max: 2, pattern: serviceCodePattern},
	{name: "merchantId", required: true, max: 64},
}

type queryResponse struct {
	result
	OriginalReferenceNo        string    `json:"originalReferenceNo"`
	OriginalPartnerReferenceNo string    `json:"originalPartnerReferenceNo"`
	ServiceCode                string    `json:"serviceCode"`
	LatestTransactionStatus    string    `json:"latestTransactionStatus"`
	TransactionStatusDesc      string    `json:"transactionStatusDesc"`
	PaidTime                   string    `json:"paidTime"`
	Amount                     amount    `json:"amount"`
	FeeAmount                  amount    `json:"feeAmount"`
	AdditionalInfo             queryInfo `json:"additionalInfo"`
}

type queryInfo struct {
	ApprovalCode   string `json:"approvalCode"`
	ConvenienceFee string `json:"convenienceFee"`
	IssuerID       string `json:"issuerId"`
	IssuerName     string `json:"issuerName"`
	TerminalID     string `json:"terminalId"`
	CustomerName   string `json:"customerName"`
}

// find returns the transaction for a partner reference. DOKU's own reference is
// checked too when it was sent. A pending QR past its expiry becomes canceled.
func (s *Server) find(merchantID, partnerRef, ref string, now time.Time) *transaction {
	tx := s.txs[partnerRef]
	if tx == nil || merchantID != s.cfg.MerchantID || (ref != "" && ref != tx.ReferenceNo) {
		return nil
	}
	if tx.Status == statusPending && !now.Before(tx.ExpiresAt) {
		tx.Status = statusCanceled
	}
	return tx
}

func (s *Server) query(f fields, now time.Time) (any, *apiError) {
	tx := s.find(f["merchantId"], f["originalPartnerReferenceNo"], f["originalReferenceNo"], now)
	if tx == nil {
		return nil, errTxNotFound
	}
	info := queryInfo{ApprovalCode: tx.ApprovalCode, ConvenienceFee: "0.00", TerminalID: tx.TerminalID}
	if !tx.PaidAt.IsZero() {
		info.IssuerID, info.IssuerName, info.CustomerName = "93600000", "MOCK ISSUER", "MOCK CUSTOMER"
	}
	return queryResponse{
		result:                     success(svcQuery),
		OriginalReferenceNo:        tx.ReferenceNo,
		OriginalPartnerReferenceNo: tx.PartnerReferenceNo,
		ServiceCode:                f["serviceCode"],
		LatestTransactionStatus:    tx.Status,
		TransactionStatusDesc:      statusDesc[tx.Status],
		PaidTime:                   formatTime(tx.PaidAt),
		Amount:                     tx.Amount,
		FeeAmount:                  amount{"0.00", tx.Amount.Currency},
		AdditionalInfo:             info,
	}, nil
}
````

`internal/mock/doku/refund.go`:

````go
package doku

import (
	"strconv"
	"strings"
	"time"
)

var refundRules = []rule{
	{name: "originalPartnerReferenceNo", required: true, max: 64},
	{name: "originalReferenceNo", max: 64},
	{name: "partnerRefundNo", required: true, max: 64},
	{name: "merchantId", required: true, max: 64},
	{name: "refundAmount.value", required: true, pattern: amountPattern},
	{name: "refundAmount.currency", required: true, pattern: currencyPattern},
	{name: "reason", required: true, max: 256},
	{name: "additionalInfo.approvalCode", required: true, max: 32},
}

type refundResponse struct {
	result
	OriginalReferenceNo        string `json:"originalReferenceNo"`
	OriginalPartnerReferenceNo string `json:"originalPartnerReferenceNo"`
	RefundNo                   string `json:"refundNo"`
	PartnerRefundNo            string `json:"partnerRefundNo"`
	RefundAmount               amount `json:"refundAmount"`
	RefundTime                 string `json:"refundTime"`
}

// rupiah reads an amount that already matched amountPattern ("15000.00").
func rupiah(value string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSuffix(value, ".00"), 10, 64)
	return n
}

// refund accepts several partial refunds, up to the paid amount in total. DOKU
// does not document whether it allows more than one.
func (s *Server) refund(f fields, now time.Time) (any, *apiError) {
	tx := s.find(f["merchantId"], f["originalPartnerReferenceNo"], f["originalReferenceNo"], now)
	if tx == nil {
		return nil, errTxNotFound
	}
	if tx.Status != statusSuccess && tx.Status != statusRefunded {
		return nil, errNotPermitted
	}
	if code, sent := f["additionalInfo.approvalCode"]; sent && code != tx.ApprovalCode {
		return nil, errFormat("additionalInfo.approvalCode")
	}
	value := rupiah(f["refundAmount.value"])
	if value == 0 {
		return nil, errFormat("refundAmount.value")
	}
	if tx.refundNos[f["partnerRefundNo"]] {
		return nil, errConflict
	}
	if tx.Refunded+value > rupiah(tx.Amount.Value) {
		return nil, errAmountLimit
	}
	if tx.refundNos == nil {
		tx.refundNos = map[string]bool{}
	}
	tx.refundNos[f["partnerRefundNo"]] = true
	tx.Refunded += value
	tx.Status = statusRefunded
	return refundResponse{
		result:                     success(svcRefund),
		OriginalReferenceNo:        tx.ReferenceNo,
		OriginalPartnerReferenceNo: tx.PartnerReferenceNo,
		RefundNo:                   s.nextRef(now),
		PartnerRefundNo:            f["partnerRefundNo"],
		RefundAmount:               amount{f["refundAmount.value"], f["refundAmount.currency"]},
		RefundTime:                 formatTime(now),
	}, nil
}
````

`internal/mock/doku/expire.go`:

````go
package doku

import "time"

var expireRules = []rule{
	{name: "partnerReferenceNo", required: true, max: 64},
	{name: "referenceNo", required: true, max: 64},
	{name: "merchantId", required: true, max: 64},
	{name: "reason", max: 128},
}

type expireResponse struct {
	result
	PartnerReferenceNo string `json:"partnerReferenceNo"`
	ReferenceNo        string `json:"referenceNo"`
	ExpiredDate        string `json:"expiredDate"`
}

func (s *Server) expire(f fields, now time.Time) (any, *apiError) {
	tx := s.find(f["merchantId"], f["partnerReferenceNo"], f["referenceNo"], now)
	if tx == nil {
		return nil, errQRNotFound
	}
	switch tx.Status {
	case statusPending:
	case statusCanceled:
		return nil, errQRExpired
	default:
		return nil, errNotPermitted
	}
	tx.Status = statusCanceled
	tx.ExpiresAt = now
	return expireResponse{
		result:             success(svcExpire),
		PartnerReferenceNo: tx.PartnerReferenceNo,
		ReferenceNo:        tx.ReferenceNo,
		ExpiredDate:        formatTime(now),
	}, nil
}
````

`internal/mock/doku/control.go`:

````go
package doku

import (
	"fmt"
	"net/http"
)

// The /__mock endpoints are not part of DOKU. They play the customer's side,
// which DOKU's sandbox offers through its web simulator.
func (s *Server) controlRoutes() {
	s.mux.HandleFunc("GET /__mock/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	s.mux.HandleFunc("GET /__mock/qris/{ref}", s.control(func(*transaction) {}, false))
	s.mux.HandleFunc("POST /__mock/qris/{ref}/pay", s.control(func(tx *transaction) {
		tx.Status = statusSuccess
		tx.PaidAt = s.cfg.Now()
		s.seq++
		tx.ApprovalCode = fmt.Sprintf("%06d", s.seq%1000000)
	}, true))
	s.mux.HandleFunc("POST /__mock/qris/{ref}/fail", s.control(func(tx *transaction) {
		tx.Status = statusFailed
	}, true))
}

// control looks up {ref} (the partnerReferenceNo), applies change and returns
// the transaction. needPending refuses a change to a QR that is already final.
func (s *Server) control(change func(*transaction), needPending bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		tx := s.find(s.cfg.MerchantID, r.PathValue("ref"), "", s.cfg.Now())
		if tx == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown partnerReferenceNo"})
			return
		}
		if needPending && tx.Status != statusPending {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "transaction is " + statusDesc[tx.Status]})
			return
		}
		change(tx)
		writeJSON(w, http.StatusOK, tx)
	}
}
````

Di `server.go`, ganti seluruh fungsi `routes`:

````go
func (s *Server) routes() {
	s.mux.HandleFunc("POST "+pathToken, s.handleToken)
	s.handle(pathGenerate, svcGenerate, generateRules, s.generate)
	s.handle(pathQuery, svcQuery, queryRules, s.query)
	s.handle(pathRefund, svcRefund, refundRules, s.refund)
	s.handle(pathExpire, svcExpire, expireRules, s.expire)
	s.controlRoutes()
}
````

- [ ] **Step 4: Pastikan tes lolos**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/mock/doku
git commit -m "feat(mock): add DOKU QRIS query, refund, expire and payment control"
```

---

### Task 5: Skenario error dan timeout

**Files:**
- Create: `internal/mock/doku/scenario.go`
- Modify: `internal/mock/doku/server.go` (struct `Server`, `New`, `handle`), `internal/mock/doku/control.go` (`controlRoutes`)
- Test: `internal/mock/doku/scenario_test.go`

**Interfaces:**
- Consumes: `handle`, `controlRoutes`, `writeError`.
- Produces: `POST /__mock/scenarios` dengan body `{operation, httpStatus, caseCode, responseMessage, delayMs, times}`; `DELETE /__mock/scenarios`; `(*Server).runScenario(w, path, service) (delay time.Duration, answered bool)`.

- [ ] **Step 1: Tulis tes yang gagal**

`internal/mock/doku/scenario_test.go`:

````go
package doku

import (
	"testing"
	"time"
)

func TestScenario_FailsThenRecovers(t *testing.T) {
	h := newHarness(t)
	r := h.send("POST", "/__mock/scenarios",
		`{"operation":"generate","httpStatus":500,"caseCode":"01","responseMessage":"Internal Server Error","times":2}`, nil)
	if r.status != 201 {
		t.Fatalf("add scenario: %d %v", r.status, r.body)
	}
	// The same X-EXTERNAL-ID is reused on purpose: a failed call must not use it up.
	hd := h.headers(pathGenerate, generateBody)
	for i := 0; i < 2; i++ {
		h.send("POST", pathGenerate, generateBody, hd).want(t, "5004701", "Internal Server Error")
	}
	h.send("POST", pathGenerate, generateBody, hd).want(t, "2004700", msgSuccess)
}

func TestScenario_DelayStillProcesses(t *testing.T) {
	h := newHarness(t)
	h.send("POST", "/__mock/scenarios", `{"operation":"generate","delayMs":30}`, nil)
	start := time.Now()
	h.create()
	if time.Since(start) < 30*time.Millisecond {
		t.Error("delay was not applied")
	}
}

// A client that times out and retries must see that DOKU already has the request.
func TestScenario_DelayedCallIsProcessedBeforeTheWait(t *testing.T) {
	h := newHarness(t)
	h.send("POST", "/__mock/scenarios", `{"operation":"generate","delayMs":300}`, nil)
	hd := h.headers(pathGenerate, generateBody)
	first := make(chan reply, 1)
	go func() { first <- h.send("POST", pathGenerate, generateBody, hd) }()
	for h.send("GET", "/__mock/qris/TX-1", "", nil).status != 200 {
		time.Sleep(time.Millisecond)
	}
	h.send("POST", pathGenerate, generateBody, hd).want(t, "4094700", "Conflict")
	select {
	case <-first:
		t.Fatal("the delayed call answered before the retry")
	default:
	}
	(<-first).want(t, "2004700", msgSuccess)
}

func TestScenario_Clear(t *testing.T) {
	h := newHarness(t)
	h.send("POST", "/__mock/scenarios", `{"operation":"generate","httpStatus":500,"caseCode":"01"}`, nil)
	h.send("DELETE", "/__mock/scenarios", "", nil)
	h.create()
}

func TestScenario_RejectsBadInput(t *testing.T) {
	h := newHarness(t)
	for _, body := range []string{
		`{`, `{}`, `{"operation":"generate"}`, `{"operation":"pay","delayMs":10}`,
		`{"operation":"generate","httpStatus":200,"caseCode":"00"}`,
		`{"operation":"generate","httpStatus":500,"caseCode":"1"}`,
		`{"operation":"generate","delayMs":60001}`,
	} {
		if r := h.send("POST", "/__mock/scenarios", body, nil); r.status != 400 {
			t.Errorf("%s: %d, want 400", body, r.status)
		}
	}
}
````

- [ ] **Step 2: Pastikan tes gagal**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: FAIL, `add scenario` menjawab 404

- [ ] **Step 3: Implementasi**

`internal/mock/doku/scenario.go`:

````go
package doku

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const maxDelay = time.Minute

// scenario makes the next calls to one operation slow, or fail on purpose.
type scenario struct {
	Operation       string `json:"operation"` // generate, query, refund or expire
	HTTPStatus      int    `json:"httpStatus"`
	CaseCode        string `json:"caseCode"`
	ResponseMessage string `json:"responseMessage"`
	DelayMS         int    `json:"delayMs"`
	Times           int    `json:"times"` // how many calls it applies to; default 1
}

var operationPaths = map[string]string{
	"generate": pathGenerate,
	"query":    pathQuery,
	"refund":   pathRefund,
	"expire":   pathExpire,
}

func (s *Server) addScenario(w http.ResponseWriter, r *http.Request) {
	var sc scenario
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&sc)
	path := operationPaths[sc.Operation]
	badError := sc.HTTPStatus != 0 && (sc.HTTPStatus < 400 || sc.HTTPStatus > 599 || len(sc.CaseCode) != 2)
	badDelay := sc.DelayMS < 0 || time.Duration(sc.DelayMS)*time.Millisecond > maxDelay
	if err != nil || path == "" || badError || badDelay || sc.Times < 0 || (sc.HTTPStatus == 0 && sc.DelayMS == 0) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "need operation (generate|query|refund|expire), and httpStatus 400-599 with a 2-digit caseCode, or delayMs 1-60000",
		})
		return
	}
	if sc.Times == 0 {
		sc.Times = 1
	}
	s.mu.Lock()
	s.scenarios[path] = &sc
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, sc)
}

func (s *Server) clearScenarios(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	clear(s.scenarios)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"status": "cleared"})
}

// runScenario applies the scenario set for path. With an error it answers the
// call itself and returns answered. With only a delay it returns the delay: the
// caller processes the request and then waits before answering, which is the
// "timeout, but DOKU processed it" case.
func (s *Server) runScenario(w http.ResponseWriter, path, service string) (delay time.Duration, answered bool) {
	s.mu.Lock()
	sc := s.scenarios[path]
	if sc == nil {
		s.mu.Unlock()
		return 0, false
	}
	run := *sc
	if sc.Times--; sc.Times == 0 {
		delete(s.scenarios, path)
	}
	s.mu.Unlock()

	delay = time.Duration(run.DelayMS) * time.Millisecond
	if run.HTTPStatus == 0 {
		return delay, false
	}
	time.Sleep(delay)
	s.cfg.Logf("%s: scenario answered %d", strings.TrimPrefix(path, "/snap-adapter"), run.HTTPStatus)
	writeError(w, service, &apiError{run.HTTPStatus, run.CaseCode, run.ResponseMessage})
	return 0, true
}
````

Di `server.go`, tambahkan field terakhir pada struct `Server`:

````go
	scenarios   map[string]*scenario // endpoint path -> active scenario
````

Di `New`, tambahkan setelah baris `txs:`:

````go
		scenarios:   map[string]*scenario{},
````

Di `handle`, tambahkan tepat sebelum `f, apiErr := validate(`. Posisinya harus sebelum `X-EXTERNAL-ID` dicatat, supaya retry setelah error simulasi tidak dianggap duplikat:

````go
		delay, answered := s.runScenario(w, path, service)
		if answered {
			return
		}
		// Runs after the lock below is released: the request has been processed,
		// and only the answer is late.
		defer func() { time.Sleep(delay) }()
````

Di `control.go`, tambahkan di akhir `controlRoutes`:

````go
	s.mux.HandleFunc("POST /__mock/scenarios", s.addScenario)
	s.mux.HandleFunc("DELETE /__mock/scenarios", s.clearScenarios)
````

- [ ] **Step 4: Pastikan tes lolos**

Run: `go test ./internal/mock/doku/ -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/mock/doku
git commit -m "feat(mock): add DOKU error and timeout scenarios"
```

---

### Task 6: Jalankan mock bersama aggregator

**Files:**
- Create: `cmd/mock-doku/main.go`, `docker-compose.mock.yml`
- Modify: `deployments/Dockerfile`, `Makefile`, `.gitignore`, `README.md` (akhir bagian 6)
- Test: `internal/mock/doku/adapter_test.go`

**Interfaces:**
- Consumes: `doku.New`, `doku.Config`, `doku.ParsePublicKey`; `qris.NewClient(qris.Settings)` yang sudah ada.
- Produces: target `make mock-keys`, `make up-mock`, `make down-mock`; env `MOCK_DOKU_ADDR`, `MOCK_DOKU_PUBLIC_KEY_PATH`, `MOCK_DOKU_CLIENT_ID`, `MOCK_DOKU_CLIENT_SECRET`, `MOCK_DOKU_MERCHANT_ID`, `MOCK_DOKU_HOST_PORT`.

- [ ] **Step 1: Tulis tes adapter asli terhadap mock**

Tes ini langsung lolos karena mock sudah lengkap. Gunanya menjaga adapter dan mock tetap cocok.

`internal/mock/doku/adapter_test.go`:

````go
package doku_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"payment-aggregator/internal/adapter/provider/doku/snap/qris"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/mock/doku"
)

// newAdapter connects the real DOKU_QRIS adapter to a running mock.
func newAdapter(t *testing.T) (*qris.Client, *httptest.Server) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(doku.New(doku.Config{
		ClientID: "MOCK-CLIENT", ClientSecret: "mock-secret", MerchantID: "MOCK-MERCHANT",
		PublicKey: &key.PublicKey, Logf: t.Logf,
	}))
	t.Cleanup(srv.Close)
	return qris.NewClient(qris.Settings{
		BaseURL: srv.URL, ClientID: "MOCK-CLIENT", ClientSecret: "mock-secret",
		MerchantID: "MOCK-MERCHANT", TerminalID: "TERM1", PostalCode: "12345",
		PrivateKey: key, Timeout: 5 * time.Second, MaxIdleConns: 1,
	}), srv
}

func TestAdapter_CreatePayRefund(t *testing.T) {
	c, srv := newAdapter(t)
	ctx := context.Background()
	created, err := c.CreatePayment(ctx, domain.VendorCreateRequest{TransactionID: "TX-1", Amount: 15000, Currency: "IDR"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(created.PaymentCode, "000201") {
		t.Errorf("PaymentCode = %q, want an EMV QR", created.PaymentCode)
	}
	wantStatus := func(want domain.TransactionStatus) {
		t.Helper()
		if got, err := c.GetPaymentStatus(ctx, created.VendorRefID); err != nil || got != want {
			t.Fatalf("status = %s, %v; want %s", got, err, want)
		}
	}
	wantStatus(domain.StatusPending)

	resp, err := http.Post(srv.URL+"/__mock/qris/TX-1/pay", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	wantStatus(domain.StatusSuccess)

	if err := c.RefundPayment(ctx, created.VendorRefID, 15000, "test"); err != nil {
		t.Fatalf("refund: %v", err)
	}
	wantStatus(domain.StatusRefunded)
}

// Generate already follows DOKU's documentation, so it must pass in strict mode.
func TestAdapter_CreateIsAcceptedInStrictMode(t *testing.T) {
	c, _ := newAdapter(t)
	if _, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{TransactionID: "TX-1", Amount: 15000, Currency: "IDR"}); err != nil {
		t.Fatal(err)
	}
}
````

Run: `go test ./internal/mock/doku/ -run TestAdapter -v -count=1`
Expected: PASS untuk `TestAdapter_CreatePayRefund` dan `TestAdapter_CreateIsAcceptedInStrictMode`

- [ ] **Step 2: Buat binary**

`cmd/mock-doku/main.go`:

````go
// Command mock-doku serves a stand-in for DOKU's SNAP QRIS API. Development
// only: it never talks to DOKU and keeps its data in memory.
package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"payment-aggregator/internal/mock/doku"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run() error {
	if os.Getenv("APP_ENV") == "production" {
		return errors.New("mock-doku must not run in production")
	}
	pem, err := os.ReadFile(env("MOCK_DOKU_PUBLIC_KEY_PATH", ".mock/doku/doku_qris_public.pem"))
	if err != nil {
		return err
	}
	pub, err := doku.ParsePublicKey(pem)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr: env("MOCK_DOKU_ADDR", "127.0.0.1:8090"),
		Handler: doku.New(doku.Config{
			ClientID:     env("MOCK_DOKU_CLIENT_ID", "MOCK-CLIENT"),
			ClientSecret: env("MOCK_DOKU_CLIENT_SECRET", "mock-secret"),
			MerchantID:   env("MOCK_DOKU_MERCHANT_ID", "MOCK-MERCHANT"),
			PublicKey:    pub,
			Logf:         log.Printf,
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("mock-doku listening on %s", srv.Addr)
	return srv.ListenAndServe()
}
````

- [ ] **Step 3: Tambahkan target Makefile dan `.gitignore`**

Tambahkan `mock-keys up-mock down-mock` ke baris `.PHONY` di `Makefile`, lalu di akhir berkas:

````makefile
# Throwaway RSA pair for the DOKU mock. World-readable because the containers
# run as another user; never use these keys with the real DOKU.
mock-keys: .mock/doku/doku_qris_public.pem

.mock/doku/doku_qris_public.pem:
	mkdir -p .mock/doku
	openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out .mock/doku/doku_qris_private.pem
	openssl pkey -in .mock/doku/doku_qris_private.pem -pubout -out $@
	chmod 644 .mock/doku/*.pem

up-mock: mock-keys
	docker compose -f docker-compose.yml -f docker-compose.mock.yml up -d --build

down-mock:
	docker compose -f docker-compose.yml -f docker-compose.mock.yml down
````

Di akhir `.gitignore`:

```gitignore

# Generated keys for the DOKU mock (make mock-keys)
.mock/
```

- [ ] **Step 4: Cek binary**

Run: `make mock-keys && go run ./cmd/mock-doku`

Di terminal lain:

```bash
curl -s localhost:8090/__mock/health
# {"status":"ok"}
curl -s -X POST localhost:8090/authorization/v1/access-token/b2b -d '{}'
# {"responseCode":"4017300","responseMessage":"Unauthorized. Unknown Client"}
```

Hentikan dengan Ctrl+C.

- [ ] **Step 5: Tambahkan image dan compose**

Di `deployments/Dockerfile`, setelah baris build `worker` pada stage `builder`:

```dockerfile
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/mock-doku ./cmd/mock-doku
```

Di akhir berkas:

```dockerfile

FROM gcr.io/distroless/static-debian12:nonroot AS mock-doku
COPY --from=builder /out/mock-doku /usr/local/bin/mock-doku
USER nonroot:nonroot
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/mock-doku"]
```

`docker-compose.mock.yml`:

````yaml
# Runs the aggregator against a local DOKU QRIS mock instead of DOKU's sandbox.
# Start with: make up-mock
x-doku-mock-env: &doku-mock-env
  VENDORS_ENABLED: doku_qris
  VENDORS_DEFAULT: doku_qris
  DOKU_QRIS_BASE_URL: http://mock-doku:8090
  DOKU_QRIS_CLIENT_ID: MOCK-CLIENT
  DOKU_QRIS_CLIENT_SECRET: mock-secret
  DOKU_QRIS_MERCHANT_ID: MOCK-MERCHANT
  DOKU_QRIS_TERMINAL_ID: TERM1
  DOKU_QRIS_POSTAL_CODE: "12345"

services:
  mock-doku:
    build:
      context: .
      dockerfile: deployments/Dockerfile
      target: mock-doku
    environment:
      MOCK_DOKU_ADDR: ":8090"
      MOCK_DOKU_PUBLIC_KEY_PATH: /keys/doku_qris_public.pem
    volumes:
      - ./.mock/doku:/keys:ro
    ports:
      # Localhost only: the /__mock endpoints have no authentication.
      - "127.0.0.1:${MOCK_DOKU_HOST_PORT:-8090}:8090"

  api:
    environment: *doku-mock-env
    volumes:
      - ./.mock/doku:/etc/payment-aggregator/secrets:ro
    depends_on:
      mock-doku:
        condition: service_started

  worker:
    environment: *doku-mock-env
    volumes:
      - ./.mock/doku:/etc/payment-aggregator/secrets:ro
    depends_on:
      mock-doku:
        condition: service_started
````

Run: `docker compose -f docker-compose.yml -f docker-compose.mock.yml config --quiet`
Expected: tidak ada error

- [ ] **Step 6: Uji alur lengkap di Docker**

`make up-mock` memakai nama project dan volume yang sama dengan `make up`, jadi container `api` dan `worker` yang sedang berjalan akan diganti. Pastikan stack itu boleh diganti.

```bash
make up-mock
```

Migrasi dijalankan otomatis oleh service `migrate`.

Lalu buat pembayaran ke channel yang dirutekan ke `DOKU_QRIS`. Cara membuat channel, merchant, dan signature ada di `test/e2e/doku_sandbox_flow_test.go` langkah 1 sampai 3 (ganti `vendorCode` menjadi `DOKU_QRIS`). Ambil ID transaksi dari `transaction.inbound`, kemudian:

```bash
curl -s -X POST localhost:8090/__mock/qris/<transaction-id>/pay
```

Expected:
- `payment_code` transaksi berawalan `000201` dan `payment_method` = `QRIS`.
- Status menjadi `SUCCESS` sekitar 2 sampai 3 menit setelah transaksi dibuat. Worker berjalan tiap 30 detik, tetapi hanya memeriksa transaksi yang berumur lebih dari 2 menit.
- `docker compose -f docker-compose.yml -f docker-compose.mock.yml logs mock-doku` memuat `WARN ... originalReferenceNo`.

- [ ] **Step 7: Dokumentasikan di README**

Tambahkan di akhir bagian "6. Testing & Load Testing":

````markdown
### Mock DOKU QRIS (tanpa kredensial DOKU)
`make up-mock` menjalankan stack dengan vendor `DOKU_QRIS` yang diarahkan ke mock lokal (`cmd/mock-doku`, `localhost:8090`). Data mock hilang saat container restart. `{ref}` adalah ID transaksi aggregator.

```bash
# Simulasikan pelanggan membayar atau gagal membayar
curl -X POST localhost:8090/__mock/qris/{ref}/pay
curl -X POST localhost:8090/__mock/qris/{ref}/fail
curl localhost:8090/__mock/qris/{ref}

# Dua panggilan generate berikutnya dijawab 500
curl -X POST localhost:8090/__mock/scenarios -d '{"operation":"generate","httpStatus":500,"caseCode":"01","responseMessage":"Internal Server Error","times":2}'
# Timeout: DOKU tetap memproses, tetapi jawabannya terlambat 10 detik
curl -X POST localhost:8090/__mock/scenarios -d '{"operation":"generate","delayMs":10000}'
curl -X DELETE localhost:8090/__mock/scenarios
```

Mock menolak request yang tidak memuat semua field wajib di dokumentasi DOKU.
````

- [ ] **Step 8: Jalankan semua pemeriksaan**

Run: `go vet ./cmd/mock-doku ./internal/mock/... && make test`
Expected: PASS

- [ ] **Step 9: Commit**

```bash
git add cmd/mock-doku internal/mock/doku docker-compose.mock.yml deployments/Dockerfile Makefile .gitignore README.md
git commit -m "feat(mock): run the aggregator against a local DOKU QRIS mock"
```
