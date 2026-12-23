package qris

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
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
	pathToken        = "/authorization/v1/access-token/b2b"
	pathQRGenerate   = "/snap-adapter/b2b/v1.0/qr/qr-mpm-generate"
	pathQRQuery      = "/snap-adapter/b2b/v1.0/qr/qr-mpm-query"
	pathQRRefund     = "/snap-adapter/b2b/v1.0/qr/qr-mpm-refund"
	pathQRExpire     = "/snap-adapter/b2b/v1.0/qr/qr-expire"
	serviceCodeQuery = "47" // fixed by DOKU for the QRIS query

	// tokenSafetyMargin renews the B2B token a minute before it expires.
	tokenSafetyMargin = time.Minute
	// qrValidity is the validityPeriod sent with each QR (ISO 8601).
	qrValidity  = "PT24H"
	maxRespBody = 1 << 20
)

// Client talks to DOKU's SNAP QRIS API. It is a separate vendor (DOKU_QRIS)
// from the Checkout client in the doku package, because the two use different
// authentication and endpoints.
type Client struct {
	baseURL      string
	clientID     string
	clientSecret string
	merchantID   string
	terminalID   string
	postalCode   string
	privateKey   *rsa.PrivateKey
	httpClient   *http.Client
	now          func() time.Time

	mu          sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

type Settings struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
	MerchantID   string
	TerminalID   string
	PostalCode   string
	PrivateKey   *rsa.PrivateKey
	Timeout      time.Duration
	MaxIdleConns int
}

func NewClient(s Settings) *Client {
	return &Client{
		baseURL:      s.BaseURL,
		clientID:     s.ClientID,
		clientSecret: s.ClientSecret,
		merchantID:   s.MerchantID,
		terminalID:   s.TerminalID,
		postalCode:   s.PostalCode,
		privateKey:   s.PrivateKey,
		now:          time.Now,
		httpClient: &http.Client{
			Timeout: s.Timeout,
			Transport: vendor.CaptureTransport{Base: &http.Transport{
				MaxIdleConns:        s.MaxIdleConns * 2,
				MaxIdleConnsPerHost: s.MaxIdleConns,
				IdleConnTimeout:     vendor.IdleConnTimeout,
				TLSHandshakeTimeout: 3 * time.Second,
			}},
		},
	}
}

func (c *Client) Code() string { return "DOKU_QRIS" }

// snapResponse holds the fields shared by every SNAP QRIS response.
type snapResponse struct {
	ResponseCode    string `json:"responseCode"`
	ResponseMessage string `json:"responseMessage"`
}

// token returns a valid B2B access token, requesting a new one when the cached
// one is missing or close to expiry.
func (c *Client) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.accessToken != "" && now.Before(c.tokenExpiry.Add(-tokenSafetyMargin)) {
		return c.accessToken, nil
	}
	if c.privateKey == nil {
		return "", fmt.Errorf("%w: doku qris private key not configured", domain.ErrUnauthorized)
	}

	ts := snapTimestamp(now)
	sig, err := signTokenRequest(c.privateKey, c.clientID, ts)
	if err != nil {
		return "", err
	}
	body := []byte(`{"grantType":"client_credentials"}`)
	status, respBody, err := c.do(ctx, http.MethodPost, pathToken, body, map[string]string{
		"X-TIMESTAMP":  ts,
		"X-CLIENT-KEY": c.clientID,
		"X-SIGNATURE":  sig,
	})
	if err != nil {
		return "", err
	}
	var parsed struct {
		snapResponse
		AccessToken string      `json:"accessToken"`
		ExpiresIn   json.Number `json:"expiresIn"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("doku qris token response: %w", err)
	}
	if status != http.StatusOK || !strings.HasPrefix(parsed.ResponseCode, "200") || parsed.AccessToken == "" {
		return "", fmt.Errorf("%w: doku qris token %s %s", domain.ErrUnauthorized, parsed.ResponseCode, parsed.ResponseMessage)
	}
	seconds, err := parsed.ExpiresIn.Int64()
	if err != nil || seconds <= 0 {
		seconds = 900 // DOKU's documented default
	}
	c.accessToken = parsed.AccessToken
	c.tokenExpiry = now.Add(time.Duration(seconds) * time.Second)
	return c.accessToken, nil
}

func (c *Client) resetToken() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.accessToken = ""
}

// do sends one POST and returns the status and body. Network and 5xx/429
// failures come back as TransientError so the registry retries them.
func (c *Client) do(ctx context.Context, method, path string, body []byte, headers map[string]string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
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
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxRespBody))
	if err != nil {
		return 0, nil, &resilience.TransientError{Err: err}
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return resp.StatusCode, respBody, &resilience.TransientError{
			Err:        fmt.Errorf("doku qris http status %d", resp.StatusCode),
			StatusCode: resp.StatusCode,
		}
	}
	return resp.StatusCode, respBody, nil
}

// signedPost sends a QRIS request. If DOKU rejects the access token, it fetches a
// new one and repeats the call once: a call refused for its token was not processed.
func (c *Client) signedPost(ctx context.Context, path, extID string, payload any) ([]byte, error) {
	respBody, err := c.signedPostOnce(ctx, path, extID, payload)
	if err != nil {
		return nil, err
	}
	var parsed snapResponse
	if json.Unmarshal(respBody, &parsed) == nil && tokenRejected(parsed.ResponseCode) {
		c.resetToken()
		return c.signedPostOnce(ctx, path, extID, payload)
	}
	return respBody, nil
}

// tokenRejected reports DOKU's "Access Token Invalid (B2B)", 401XX01.
func tokenRejected(code string) bool {
	return len(code) == 7 && strings.HasPrefix(code, "401") && strings.HasSuffix(code, "01")
}

// signedPostOnce sends one request with a Bearer token and X-SIGNATURE. extID is
// X-EXTERNAL-ID. It must stay the same across retries of one transaction.
func (c *Client) signedPostOnce(ctx context.Context, path, extID string, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	token, err := c.token(ctx)
	if err != nil {
		return nil, err
	}
	ts := snapTimestamp(c.now())
	_, respBody, err := c.do(ctx, http.MethodPost, path, body, map[string]string{
		"Authorization": "Bearer " + token,
		"X-TIMESTAMP":   ts,
		"X-PARTNER-ID":  c.clientID,
		"X-EXTERNAL-ID": extID,
		"CHANNEL-ID":    "H2H",
		"X-SIGNATURE":   signQRIS(c.clientSecret, http.MethodPost, path, token, body, ts),
	})
	if err != nil {
		return nil, err
	}
	return respBody, nil
}

// checkResponse maps a SNAP responseCode to an error. A 401 means the token was
// rejected, so the cache is cleared and the call is retried with a new token.
func (c *Client) checkResponse(code, message string) error {
	switch {
	case strings.HasPrefix(code, "200"):
		return nil
	case strings.HasPrefix(code, "401"):
		c.resetToken()
		return &resilience.TransientError{Err: fmt.Errorf("doku qris unauthorized %s %s", code, message)}
	case strings.HasPrefix(code, "409"):
		// A conflict means a previous attempt may have gone through.
		return &resilience.TransientError{Err: fmt.Errorf("doku qris conflict %s %s", code, message)}
	default:
		return fmt.Errorf("%w: doku qris %s %s", domain.ErrValidation, code, message)
	}
}

type qrGenerateRequest struct {
	PartnerReferenceNo string `json:"partnerReferenceNo"`
	Amount             amount `json:"amount"`
	MerchantID         string `json:"merchantId"`
	TerminalID         string `json:"terminalId"`
	ValidityPeriod     string `json:"validityPeriod"`
	AdditionalInfo     struct {
		PostalCode string `json:"postalCode"`
		FeeType    string `json:"feeType"`
	} `json:"additionalInfo"`
}

type amount struct {
	Value    string `json:"value"`
	Currency string `json:"currency"`
}

// formatAmount renders IDR minor-unit-free amounts in DOKU's "N.00" format.
func formatAmount(v int64, currency string) amount {
	return amount{Value: strconv.FormatInt(v, 10) + ".00", Currency: currency}
}

func (c *Client) CreatePayment(ctx context.Context, req domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	var payload qrGenerateRequest
	payload.PartnerReferenceNo = req.TransactionID
	payload.Amount = formatAmount(req.Amount, req.Currency)
	payload.MerchantID = c.merchantID
	payload.TerminalID = c.terminalID
	payload.ValidityPeriod = qrValidity
	payload.AdditionalInfo.PostalCode = c.postalCode
	payload.AdditionalInfo.FeeType = "1" // No Tips

	// Derived from the transaction id, so retries of the same payment reuse it.
	respBody, err := c.signedPost(ctx, pathQRGenerate, externalID(req.TransactionID), payload)
	if err != nil {
		return failedCreate(req, err)
	}
	var parsed struct {
		snapResponse
		ReferenceNo        string `json:"referenceNo"`
		PartnerReferenceNo string `json:"partnerReferenceNo"`
		QRContent          string `json:"qrContent"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return domain.VendorCreateResponse{}, fmt.Errorf("doku qris generate response: %w", err)
	}
	if err := c.checkResponse(parsed.ResponseCode, parsed.ResponseMessage); err != nil {
		return failedCreate(req, err)
	}
	return domain.VendorCreateResponse{
		// vendor_ref_id stores the partnerReferenceNo (our transaction id). It
		// is the one reference every later call can use, and DOKU accepts it.
		VendorRefID:   req.TransactionID,
		ReferenceNo:   parsed.ReferenceNo,
		Status:        domain.StatusPending,
		PaymentCode:   parsed.QRContent,
		PaymentMethod: "QRIS",
		ExpiresAt:     c.now().Add(24 * time.Hour).Unix(),
	}, nil
}

// failedCreate keeps our reference when the outcome is unknown (timeout, 5xx,
// conflict). DOKU may hold the payment, and reconciliation looks it up by this value.
func failedCreate(req domain.VendorCreateRequest, err error) (domain.VendorCreateResponse, error) {
	if resilience.IsTransient(err) {
		return domain.VendorCreateResponse{VendorRefID: req.TransactionID}, err
	}
	return domain.VendorCreateResponse{}, err
}

// mapQRStatus maps latestTransactionStatus from the QRIS query to our status.
// 00 success, 03 pending, 04 refunded, 05 cancelled, 06 failed.
func mapQRStatus(code string) domain.TransactionStatus {
	switch code {
	case "00":
		return domain.StatusSuccess
	case "04":
		return domain.StatusRefunded
	case "05":
		return domain.StatusCancelled
	case "06":
		return domain.StatusFailed
	default:
		return domain.StatusPending
	}
}

func (c *Client) GetPaymentStatus(ctx context.Context, ref domain.VendorPaymentRef) (domain.TransactionStatus, error) {
	res, err := c.query(ctx, ref)
	if err != nil {
		return "", err
	}
	return mapQRStatus(res.LatestTransactionStatus), nil
}

type queryResult struct {
	snapResponse
	LatestTransactionStatus string `json:"latestTransactionStatus"`
	AdditionalInfo          struct {
		ApprovalCode string `json:"approvalCode"`
	} `json:"additionalInfo"`
}

// query reads a payment. DOKU requires originalReferenceNo, but we do not have it when the
// generate call timed out. The field is then left out, and DOKU may refuse the query.
func (c *Client) query(ctx context.Context, ref domain.VendorPaymentRef) (queryResult, error) {
	payload := map[string]string{
		"originalPartnerReferenceNo": ref.VendorRefID,
		"serviceCode":                serviceCodeQuery,
		"merchantId":                 c.merchantID,
	}
	if ref.ReferenceNo != "" {
		payload["originalReferenceNo"] = ref.ReferenceNo
	}
	var res queryResult
	if err := c.call(ctx, pathQRQuery, ref.VendorRefID, payload, &res); err != nil {
		return res, err
	}
	if strings.HasPrefix(res.ResponseCode, "404") && strings.HasSuffix(res.ResponseCode, "01") {
		return res, fmt.Errorf("%w: doku qris %s %s", domain.ErrNotFound, res.ResponseCode, res.ResponseMessage)
	}
	return res, c.checkResponse(res.ResponseCode, res.ResponseMessage)
}

// call posts payload with a new X-EXTERNAL-ID and decodes the answer into out.
func (c *Client) call(ctx context.Context, path, seed string, payload, out any) error {
	extID := externalID(path + "|" + seed + "|" + uuid.NewString())
	respBody, err := c.signedPost(ctx, path, extID, payload)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		// DOKU received the request, so what it did with it is unknown.
		return &resilience.TransientError{Err: fmt.Errorf("doku qris response: %w", err)}
	}
	return nil
}

// CancelPayment expires the QR, so it can no longer be paid.
func (c *Client) CancelPayment(ctx context.Context, ref domain.VendorPaymentRef) error {
	var res snapResponse
	if err := c.call(ctx, pathQRExpire, ref.VendorRefID, map[string]string{
		"partnerReferenceNo": ref.VendorRefID,
		"referenceNo":        ref.ReferenceNo,
		"merchantId":         c.merchantID,
	}, &res); err != nil {
		return err
	}
	switch {
	case strings.HasPrefix(res.ResponseCode, "400") && strings.HasSuffix(res.ResponseCode, "00"):
		return nil // "QR is Expired": it can no longer be paid either way
	case strings.HasPrefix(res.ResponseCode, "403"):
		return fmt.Errorf("%w: doku qris %s %s", domain.ErrInvalidStateTransition, res.ResponseCode, res.ResponseMessage)
	}
	return c.checkResponse(res.ResponseCode, res.ResponseMessage)
}

// SupportsChannel implements domain.ChannelChecker. Operators may still route channels with
// other codes here through the channel configuration.
func (c *Client) SupportsChannel(code string) bool { return strings.EqualFold(code, "QRIS") }

// RefundRetrySafe: DOKU identifies a refund by partnerRefundNo.
func (c *Client) RefundRetrySafe() bool { return true }

// RefundPayment looks the payment up first. DOKU requires its approvalCode, and the lookup
// also shows whether an earlier try of this refund went through.
func (c *Client) RefundPayment(ctx context.Context, req domain.VendorRefundRequest) error {
	payment, err := c.query(ctx, req.VendorPaymentRef)
	if err != nil {
		return unresolvedIf(req.Resumed, err)
	}
	// Only one refund is undecided at a time, so a refunded payment without earlier
	// refunds means this one was processed.
	maybeDone := req.Resumed && mapQRStatus(payment.LatestTransactionStatus) == domain.StatusRefunded
	if maybeDone && req.AlreadyRefunded == 0 {
		return nil
	}

	reason := []rune(req.Reason)
	if len(reason) > 256 {
		reason = reason[:256]
	}
	var res snapResponse
	if err := c.call(ctx, pathQRRefund, req.RefundNo, map[string]any{
		"originalPartnerReferenceNo": req.VendorRefID,
		"originalReferenceNo":        req.ReferenceNo,
		"partnerRefundNo":            externalID(req.RefundNo), // digits only, within DOKU's length limit
		"merchantId":                 c.merchantID,
		"refundAmount":               formatAmount(req.Amount, "IDR"),
		"reason":                     string(reason),
		"additionalInfo":             map[string]string{"approvalCode": payment.AdditionalInfo.ApprovalCode},
	}, &res); err != nil {
		return err
	}
	if maybeDone && strings.HasPrefix(res.ResponseCode, "409") {
		return nil // DOKU already has this partnerRefundNo
	}
	return unresolvedIf(maybeDone, c.checkResponse(res.ResponseCode, res.ResponseMessage))
}

// unresolvedIf turns a definite error into an unknown outcome when an earlier try of the
// same refund may have gone through.
func unresolvedIf(maybeDone bool, err error) error {
	if err == nil || !maybeDone || resilience.IsTransient(err) {
		return err
	}
	return &resilience.TransientError{Err: err}
}

// VerifyWebhook and ParseWebhook are not implemented: the QRIS payment
// notification format and its signature check are not documented in the
// pages reviewed. Status is kept current by GetPaymentStatus (query).
func (c *Client) VerifyWebhook(map[string]string, []byte) error {
	return errors.New("doku qris webhook is not implemented")
}

func (c *Client) ParseWebhook([]byte) (domain.VendorWebhookEvent, error) {
	return domain.VendorWebhookEvent{}, errors.New("doku qris webhook is not implemented")
}
