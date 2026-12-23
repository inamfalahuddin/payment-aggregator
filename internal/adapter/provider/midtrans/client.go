package midtrans

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	vendor "payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"

	"github.com/bytedance/sonic"
)

type Client struct {
	baseURL    string
	serverKey  string
	httpClient *http.Client
}

func NewClient(baseURL, serverKey string, timeout time.Duration, maxIdleConns int) *Client {
	return &Client{
		baseURL:   baseURL,
		serverKey: serverKey,
		httpClient: &http.Client{
			Timeout: timeout,
			Transport: vendor.CaptureTransport{Base: &http.Transport{
				MaxIdleConns:        maxIdleConns * 2,
				MaxIdleConnsPerHost: maxIdleConns,
				IdleConnTimeout:     vendor.IdleConnTimeout,
				TLSHandshakeTimeout: 3 * time.Second,
			}},
		},
	}
}

func (c *Client) Code() string { return "MIDTRANS" }

// do sends one Core API request with Basic auth (server key as username, empty
// password) and returns the status code and body. 5xx and 429 are transient.
func (c *Client) do(ctx context.Context, method, path string, payload []byte) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return 0, nil, err
	}
	httpReq.Header.Set("Accept", "application/json")
	if payload != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	httpReq.SetBasicAuth(c.serverKey, "")

	resp, err := c.httpClient.Do(httpReq)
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
			Err:        fmt.Errorf("midtrans transient status %d: %s", resp.StatusCode, string(raw)),
			StatusCode: resp.StatusCode,
		}
	}
	return resp.StatusCode, raw, nil
}

func (c *Client) CreatePayment(ctx context.Context, req domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	charge, err := toChargePayload(req)
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	payload, err := sonic.Marshal(charge)
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	status, body, err := c.do(ctx, http.MethodPost, "/v2/charge", payload)
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	if status < 200 || status >= 300 {
		return domain.VendorCreateResponse{}, fmt.Errorf("%w: midtrans charge status %d: %s", vendor.RejectionError(status), status, string(body))
	}
	return fromChargeResponse(body)
}

func (c *Client) GetPaymentStatus(ctx context.Context, ref domain.VendorPaymentRef) (domain.TransactionStatus, error) {
	status, body, err := c.do(ctx, http.MethodGet, "/v2/"+url.PathEscape(ref.VendorRefID)+"/status", nil)
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", fmt.Errorf("midtrans status inquiry failed: %d", status)
	}
	var parsed chargeResponse
	if err := sonic.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	return mapMidtransStatus(parsed.TransactionStatus, parsed.FraudStatus), nil
}

func (c *Client) CancelPayment(ctx context.Context, ref domain.VendorPaymentRef) error {
	status, _, err := c.do(ctx, http.MethodPost, "/v2/"+url.PathEscape(ref.VendorRefID)+"/cancel", nil)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("midtrans cancel failed: %d", status)
	}
	return nil
}

func (c *Client) RefundPayment(ctx context.Context, req domain.VendorRefundRequest) error {
	payload, err := sonic.Marshal(map[string]any{
		"amount": req.Amount,
		"reason": req.Reason,
	})
	if err != nil {
		return err
	}
	status, _, err := c.do(ctx, http.MethodPost, "/v2/"+url.PathEscape(req.VendorRefID)+"/refund", payload)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("midtrans refund failed: %d", status)
	}
	return nil
}

// VerifyWebhook fails closed. Midtrans notifications are authenticated with
// signature_key = SHA512(order_id + status_code + gross_amount + server_key),
// which is not implemented yet, so every notification is rejected until it is.
func (c *Client) VerifyWebhook(_ map[string]string, _ []byte) error {
	return fmt.Errorf("%w: midtrans signature verification not implemented", domain.ErrUnauthorized)
}

func (c *Client) ParseWebhook(rawBody []byte) (domain.VendorWebhookEvent, error) {
	var parsed notificationPayload
	if err := sonic.Unmarshal(rawBody, &parsed); err != nil {
		return domain.VendorWebhookEvent{}, err
	}
	paid, err := parseGrossAmount(parsed.GrossAmount)
	if err != nil {
		return domain.VendorWebhookEvent{}, err
	}
	return domain.VendorWebhookEvent{
		VendorCode:  "MIDTRANS",
		VendorRefID: parsed.TransactionID,
		OrderID:     parsed.OrderID,
		Status:      mapMidtransStatus(parsed.TransactionStatus, parsed.FraudStatus),
		PaidAmount:  paid,
		RawPayload:  rawBody,
	}, nil
}

// parseGrossAmount converts Midtrans gross_amount ("789000.00") to whole IDR.
func parseGrossAmount(raw string) (int64, error) {
	whole, _, _ := strings.Cut(raw, ".")
	return strconv.ParseInt(whole, 10, 64)
}
