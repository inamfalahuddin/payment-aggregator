package manjo

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	vendor "payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"

	"github.com/google/uuid"
)

const (
	accessTokenPath    = "/v1.0/access-token/b2b"
	qrGeneratePath     = "/v1.0/qr/qr-mpm-generate"
	refundPath         = "/v1.0/qr/qr-mpm-refund"
	successCode        = "2007300" // access token success (SNAP)
	channelID          = "00001"
	tokenDefaultTTL    = 15 * time.Minute
	tokenRefreshMargin = time.Minute
	qrisTTL            = 24 * time.Hour
)

// wib is a fixed UTC+7 zone so timestamps do not depend on the tzdata install.
var wib = time.FixedZone("WIB", 7*3600)

type Client struct {
	baseURL      string
	clientID     string
	clientSecret string
	merchantID   string
	privateKey   *rsa.PrivateKey
	httpClient   *http.Client

	tokenMu  sync.Mutex
	token    string
	tokenExp time.Time
}

func NewClient(baseURL, clientID, clientSecret, merchantID, privateKeyPEM string, timeout time.Duration, maxIdleConns int) (*Client, error) {
	key, err := parsePrivateKey(privateKeyPEM)
	if err != nil {
		return nil, err
	}
	return &Client{
		baseURL:      baseURL,
		clientID:     clientID,
		clientSecret: clientSecret,
		merchantID:   merchantID,
		privateKey:   key,
		httpClient: &http.Client{
			Timeout: timeout,
			Transport: vendor.CaptureTransport{Base: &http.Transport{
				MaxIdleConns:        maxIdleConns * 2,
				MaxIdleConnsPerHost: maxIdleConns,
				IdleConnTimeout:     vendor.IdleConnTimeout,
				TLSHandshakeTimeout: 3 * time.Second,
			}},
		},
	}, nil
}

func (c *Client) Code() string { return "MANJO" }

func parsePrivateKey(pemData string) (*rsa.PrivateKey, error) {
	// Single-line env values carry the PEM line breaks as literal \n.
	pemData = strings.ReplaceAll(pemData, `\n`, "\n")
	block, _ := pem.Decode([]byte(pemData))
	if block == nil {
		return nil, errors.New("manjo private_key: not a PEM block")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("manjo private_key: %w", err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("manjo private_key: not an RSA key")
	}
	return key, nil
}

// timestamp returns the SNAP timestamp (yyyy-MM-ddTHH:mm:ss+07:00).
func timestamp() string {
	return time.Now().In(wib).Format("2006-01-02T15:04:05+07:00")
}

// asymmetricSignature signs clientID|timestamp with RSA-SHA256 (PKCS#1 v1.5), hex encoded.
// Used only for the access token request.
func (c *Client) asymmetricSignature(ts string) (string, error) {
	sum := sha256.Sum256([]byte(c.clientID + "|" + ts))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.privateKey, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(sig), nil
}

// symmetricSignature is the SNAP transaction signature: HMAC-SHA512 (hex) over
// METHOD:PATH:TOKEN:lower(hex(sha256(body))):TIMESTAMP, keyed with client_secret.
func (c *Client) symmetricSignature(method, path, token string, body []byte, ts string) string {
	bodyHash := sha256.Sum256(body)
	stringToSign := method + ":" + path + ":" + token + ":" + hex.EncodeToString(bodyHash[:]) + ":" + ts
	mac := hmac.New(sha512.New, []byte(c.clientSecret))
	mac.Write([]byte(stringToSign))
	return hex.EncodeToString(mac.Sum(nil))
}

// do sends one request and returns status, body. 5xx and 429 are transient.
func (c *Client) do(ctx context.Context, method, path string, headers map[string]string, body []byte) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, &resilience.TransientError{Err: err}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, nil, &resilience.TransientError{Err: err}
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return resp.StatusCode, raw, &resilience.TransientError{
			Err:        fmt.Errorf("manjo transient status %d: %s", resp.StatusCode, string(raw)),
			StatusCode: resp.StatusCode,
		}
	}
	return resp.StatusCode, raw, nil
}

// accessToken returns a cached B2B token, fetching a new one when it is missing
// or close to expiry. Fetches are serialized so concurrent callers share one request.
func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()

	if c.token != "" && time.Now().Before(c.tokenExp) {
		return c.token, nil
	}

	ts := timestamp()
	sig, err := c.asymmetricSignature(ts)
	if err != nil {
		return "", err
	}
	status, raw, err := c.do(ctx, http.MethodPost, accessTokenPath, map[string]string{
		"X-TIMESTAMP":  ts,
		"X-CLIENT-KEY": c.clientID,
		"X-SIGNATURE":  sig,
	}, []byte(`{"grantType":"client_credentials"}`))
	if err != nil {
		return "", err
	}

	var parsed accessTokenResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("manjo access token: %w", err)
	}
	if status != http.StatusOK || parsed.ResponseCode != successCode || parsed.AccessToken == "" {
		return "", fmt.Errorf("%w: manjo access token rejected (%d %s): %s", vendor.RejectionError(status), status, parsed.ResponseCode, parsed.ResponseMessage)
	}

	ttl := tokenDefaultTTL
	if secs, err := strconv.Atoi(parsed.ExpiresIn); err == nil && secs > 0 {
		ttl = time.Duration(secs) * time.Second
	}
	c.token = parsed.AccessToken
	c.tokenExp = time.Now().Add(ttl - tokenRefreshMargin)
	return c.token, nil
}

// signedHeaders builds the SNAP transaction headers for a POST body.
func (c *Client) signedHeaders(method, path, token string, body []byte) map[string]string {
	ts := timestamp()
	return map[string]string{
		"Authorization": "Bearer " + token,
		"X-TIMESTAMP":   ts,
		"X-PARTNER-ID":  c.clientID,
		"X-EXTERNAL-ID": uuid.NewString(),
		"X-SIGNATURE":   c.symmetricSignature(method, path, token, body, ts),
		"CHANNEL-ID":    channelID,
	}
}

func (c *Client) CreatePayment(ctx context.Context, req domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	if err := checkChannel(req.Channel); err != nil {
		return domain.VendorCreateResponse{}, err
	}
	if req.Currency == "" {
		req.Currency = "IDR"
	}
	body, err := json.Marshal(toQRGenerateRequest(req, c.merchantID))
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}

	status, raw, err := c.do(ctx, http.MethodPost, qrGeneratePath, c.signedHeaders(http.MethodPost, qrGeneratePath, token, body), body)
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	var parsed qrGenerateResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return domain.VendorCreateResponse{}, fmt.Errorf("manjo qr generate: %w", err)
	}
	if status != http.StatusOK || parsed.ReferenceNo == "" || parsed.QRContent == "" {
		return domain.VendorCreateResponse{}, fmt.Errorf("%w: manjo qr generate (%d %s): %s", vendor.RejectionError(status), status, parsed.ResponseCode, parsed.ResponseMessage)
	}
	return domain.VendorCreateResponse{
		VendorRefID:   parsed.ReferenceNo,
		Status:        domain.StatusPending,
		PaymentCode:   parsed.QRContent,
		PaymentMethod: "QRIS",
		ExpiresAt:     time.Now().Add(qrisTTL).Unix(),
	}, nil
}

// GetPaymentStatus is not wired yet: the SNAP QR inquiry needs a service code
// that is not in the reference code, so the caller gets an explicit error.
func (c *Client) GetPaymentStatus(_ context.Context, _ domain.VendorPaymentRef) (domain.TransactionStatus, error) {
	return "", errors.New("manjo status inquiry not implemented")
}

// CancelPayment is not supported by Manjo's QR flow in the reference code.
func (c *Client) CancelPayment(_ context.Context, _ domain.VendorPaymentRef) error {
	return fmt.Errorf("%w: manjo QR cancel is not supported", domain.ErrValidation)
}

func (c *Client) RefundPayment(ctx context.Context, req domain.VendorRefundRequest) error {
	body, err := json.Marshal(refundRequest{
		MerchantID:          c.merchantID,
		OriginalReferenceNo: req.VendorRefID,
		PartnerRefundNo:     req.RefundNo,
		RefundAmount:        amountObj(req.Amount, "IDR"),
		Reason:              req.Reason,
	})
	if err != nil {
		return err
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	status, raw, err := c.do(ctx, http.MethodPost, refundPath, c.signedHeaders(http.MethodPost, refundPath, token, body), body)
	if err != nil {
		return err
	}
	var parsed refundResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("manjo refund: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("%w: manjo refund (%d %s): %s", domain.ErrValidation, status, parsed.ResponseCode, parsed.ResponseMessage)
	}
	return nil
}

// VerifyWebhook fails closed. Manjo's notify is authenticated with a token this
// service issued to Manjo, which the aggregator does not store yet, so every
// notification is rejected until that verification is added.
func (c *Client) VerifyWebhook(_ map[string]string, _ []byte) error {
	return fmt.Errorf("%w: manjo notify verification not implemented", domain.ErrUnauthorized)
}

func (c *Client) ParseWebhook(rawBody []byte) (domain.VendorWebhookEvent, error) {
	var parsed notifyPayload
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		return domain.VendorWebhookEvent{}, err
	}
	paid, err := parseAmountValue(parsed.Amount.Value)
	if err != nil {
		return domain.VendorWebhookEvent{}, err
	}
	return domain.VendorWebhookEvent{
		VendorCode:  "MANJO",
		VendorRefID: parsed.OriginalReferenceNo,
		OrderID:     parsed.OriginalPartnerReferenceNo,
		Status:      mapManjoStatus(parsed.LatestTransactionStatus),
		PaidAmount:  paid,
		RawPayload:  rawBody,
	}, nil
}
