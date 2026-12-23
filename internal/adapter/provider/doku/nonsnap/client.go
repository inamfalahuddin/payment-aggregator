package nonsnap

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
	baseURL    string
	clientID   string
	secretKey  string
	httpClient *http.Client
}

func NewClient(baseURL, clientID, secretKey string, timeout time.Duration, maxIdleConns int) *Client {
	return &Client{
		baseURL:   baseURL,
		clientID:  clientID,
		secretKey: secretKey,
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

func (c *Client) Code() string { return "DOKU" }

func (c *Client) CreatePayment(ctx context.Context, req domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	payload, err := sonic.Marshal(toDOKUCreatePayload(req))
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}

	target := "/checkout/v1/payment"
	reqTS := time.Now().UTC().Format(time.RFC3339)
	sig := computeDOKUSignature(c.clientID, req.TransactionID, reqTS, target, payload, c.secretKey)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+target, bytes.NewReader(payload))
	if err != nil {
		return domain.VendorCreateResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Client-Id", c.clientID)
	httpReq.Header.Set("Request-Id", req.TransactionID)
	httpReq.Header.Set("Request-Timestamp", reqTS)
	httpReq.Header.Set("Digest", dokuDigest(payload))
	httpReq.Header.Set("Signature", sig)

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
			Err:        fmt.Errorf("doku transient status %d", resp.StatusCode),
			StatusCode: resp.StatusCode,
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return domain.VendorCreateResponse{}, fmt.Errorf("%w: doku status %d", vendor.RejectionError(resp.StatusCode), resp.StatusCode)
	}

	return fromDOKUCreateResponse(body)
}

func (c *Client) GetPaymentStatus(ctx context.Context, ref domain.VendorPaymentRef) (domain.TransactionStatus, error) {
	target := "/orders/v1/status/" + ref.VendorRefID
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+target, nil)
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Client-Id", c.clientID)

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
		return "", &resilience.TransientError{Err: fmt.Errorf("doku status %d", resp.StatusCode), StatusCode: resp.StatusCode}
	}
	var parsed dokuWebhookPayload
	if err := sonic.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	return mapDOKUStatus(parsed.Transaction.Status), nil
}

func (c *Client) CancelPayment(_ context.Context, _ domain.VendorPaymentRef) error {
	return fmt.Errorf("%w: doku cancel not supported for active checkout", domain.ErrValidation)
}

func (c *Client) RefundPayment(ctx context.Context, req domain.VendorRefundRequest) error {
	payload, err := sonic.Marshal(map[string]any{
		"order":  map[string]any{"invoice_number": req.VendorRefID, "amount": req.Amount},
		"reason": req.Reason,
	})
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/refunds/v1/request", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Client-Id", c.clientID)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return &resilience.TransientError{Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return &resilience.TransientError{Err: fmt.Errorf("doku refund status %d", resp.StatusCode), StatusCode: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("doku refund failed: %d", resp.StatusCode)
	}
	return nil
}
