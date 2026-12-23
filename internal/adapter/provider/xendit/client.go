package xendit

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	vendor "payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"

	"github.com/bytedance/sonic"
)

type Client struct {
	baseURL       string
	apiKey        string
	callbackToken string
	httpClient    *http.Client
}

func NewClient(baseURL, apiKey, callbackToken string, timeout time.Duration, maxIdleConns int) *Client {
	return &Client{
		baseURL:       baseURL,
		apiKey:        apiKey,
		callbackToken: callbackToken,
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

func (c *Client) Code() string { return "XENDIT" }

func (c *Client) CreatePayment(ctx context.Context, req domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	payload, err := sonic.Marshal(toXenditCreatePayload(req))
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v2/invoices", bytes.NewReader(payload))
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Idempotency-Key", req.IdempotencyKey)
	httpReq.SetBasicAuth(c.apiKey, "")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return domain.VendorCreateResponse{}, &resilience.TransientError{Err: err}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return domain.VendorCreateResponse{}, &resilience.TransientError{Err: err}
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return domain.VendorCreateResponse{}, &resilience.TransientError{
			Err:        fmt.Errorf("xendit transient status %d: %s", resp.StatusCode, string(body)),
			StatusCode: resp.StatusCode,
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return domain.VendorCreateResponse{}, fmt.Errorf("%w: xendit status %d", vendor.RejectionError(resp.StatusCode), resp.StatusCode)
	}

	return fromXenditCreateResponse(body)
}

func (c *Client) GetPaymentStatus(ctx context.Context, ref domain.VendorPaymentRef) (domain.TransactionStatus, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v2/invoices/"+ref.VendorRefID, nil)
	if err != nil {
		return "", err
	}
	httpReq.SetBasicAuth(c.apiKey, "")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", &resilience.TransientError{Err: err}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", &resilience.TransientError{Err: err}
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return "", &resilience.TransientError{Err: fmt.Errorf("xendit status %d", resp.StatusCode), StatusCode: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("xendit inquiry failed: %d", resp.StatusCode)
	}

	var parsed xenditInvoiceResponse
	if err := sonic.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	return mapXenditStatus(parsed.Status), nil
}

func (c *Client) CancelPayment(ctx context.Context, ref domain.VendorPaymentRef) error {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/invoices/"+ref.VendorRefID+"/expire!", nil)
	if err != nil {
		return err
	}
	httpReq.SetBasicAuth(c.apiKey, "")
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return &resilience.TransientError{Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return &resilience.TransientError{Err: fmt.Errorf("xendit cancel status %d", resp.StatusCode), StatusCode: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("xendit cancel failed: %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) RefundPayment(ctx context.Context, req domain.VendorRefundRequest) error {
	payload, err := sonic.Marshal(map[string]any{
		"invoice_id": req.VendorRefID,
		"amount":     req.Amount,
		"reason":     req.Reason,
	})
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/refunds", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.SetBasicAuth(c.apiKey, "")
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return &resilience.TransientError{Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return &resilience.TransientError{Err: fmt.Errorf("xendit refund status %d", resp.StatusCode), StatusCode: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("xendit refund failed: %d", resp.StatusCode)
	}
	return nil
}
