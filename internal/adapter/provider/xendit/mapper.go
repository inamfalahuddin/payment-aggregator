package xendit

import (
	"fmt"
	"strings"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/security"

	"github.com/bytedance/sonic"
)

type xenditCreatePayload struct {
	ExternalID string `json:"external_id"`
	Amount     int64  `json:"amount"`
	Currency   string `json:"currency"`
	PayerEmail string `json:"payer_email,omitempty"`
}

type xenditInvoiceResponse struct {
	ID         string `json:"id"`
	ExternalID string `json:"external_id"`
	Status     string `json:"status"`
	VANumber   string `json:"va_number"`
	InvoiceURL string `json:"invoice_url"`
	Amount     int64  `json:"amount"`
}

func toXenditCreatePayload(req domain.VendorCreateRequest) xenditCreatePayload {
	return xenditCreatePayload{
		ExternalID: req.OrderID,
		Amount:     req.Amount,
		Currency:   req.Currency,
		PayerEmail: req.CustomerEmail,
	}
}

func fromXenditCreateResponse(body []byte) (domain.VendorCreateResponse, error) {
	var parsed xenditInvoiceResponse
	if err := sonic.Unmarshal(body, &parsed); err != nil {
		return domain.VendorCreateResponse{}, err
	}
	res := domain.VendorCreateResponse{
		VendorRefID: parsed.ID,
		Status:      mapXenditStatus(parsed.Status),
		ExpiresAt:   time.Now().Add(24 * time.Hour).Unix(),
	}
	// A virtual account number is the raw instrument. Without one, the invoice is a
	// hosted link, which goes to PaymentURL and is not a payment code.
	if parsed.VANumber != "" {
		res.PaymentCode = parsed.VANumber
		res.PaymentMethod = "VIRTUAL_ACCOUNT"
	} else {
		res.PaymentURL = parsed.InvoiceURL
		res.PaymentMethod = "CHECKOUT_LINK"
	}
	return res, nil
}

func mapXenditStatus(raw string) domain.TransactionStatus {
	switch strings.ToUpper(raw) {
	case "PAID", "SETTLED", "SUCCESS":
		return domain.StatusSuccess
	case "EXPIRED":
		return domain.StatusExpired
	case "FAILED":
		return domain.StatusFailed
	default:
		return domain.StatusPending
	}
}

func (c *Client) VerifyWebhook(headers map[string]string, _ []byte) error {
	if c.callbackToken == "" {
		return fmt.Errorf("%w: xendit callback token not configured", domain.ErrUnauthorized)
	}
	var token string
	for k, v := range headers {
		if strings.EqualFold(k, "x-callback-token") {
			token = v
			break
		}
	}
	if !security.ConstantTimeEqualString(c.callbackToken, token) {
		return fmt.Errorf("%w: invalid x-callback-token", domain.ErrUnauthorized)
	}
	return nil
}

func (c *Client) ParseWebhook(rawBody []byte) (domain.VendorWebhookEvent, error) {
	var parsed xenditInvoiceResponse
	if err := sonic.Unmarshal(rawBody, &parsed); err != nil {
		return domain.VendorWebhookEvent{}, err
	}
	return domain.VendorWebhookEvent{
		VendorCode:  "XENDIT",
		VendorRefID: parsed.ID,
		OrderID:     parsed.ExternalID,
		Status:      mapXenditStatus(parsed.Status),
		PaidAmount:  parsed.Amount,
		RawPayload:  rawBody,
	}, nil
}
