package nonsnap

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/security"

	"github.com/bytedance/sonic"
)

// dokuPaymentDueMinutes is how long the DOKU checkout link stays payable. DOKU rejects
// the request with a 500 when payment_due_date is missing.
const dokuPaymentDueMinutes = 60

type dokuCreatePayload struct {
	Order struct {
		Amount        int64  `json:"amount"`
		InvoiceNumber string `json:"invoice_number"`
		Currency      string `json:"currency"`
	} `json:"order"`
	Payment struct {
		PaymentDueDate int `json:"payment_due_date"`
	} `json:"payment"`
}

type dokuCreateResponse struct {
	Response struct {
		Order struct {
			InvoiceNumber string `json:"invoice_number"`
		} `json:"order"`
		Payment struct {
			URL string `json:"url"`
		} `json:"payment"`
	} `json:"response"`
}

type dokuWebhookPayload struct {
	Order struct {
		InvoiceNumber string `json:"invoice_number"`
		Amount        int64  `json:"amount"`
	} `json:"order"`
	Transaction struct {
		Status string `json:"status"`
	} `json:"transaction"`
}

func toDOKUCreatePayload(req domain.VendorCreateRequest) dokuCreatePayload {
	var p dokuCreatePayload
	p.Order.Amount = req.Amount
	p.Order.InvoiceNumber = req.OrderID
	p.Order.Currency = req.Currency
	p.Payment.PaymentDueDate = dokuPaymentDueMinutes
	return p
}

func fromDOKUCreateResponse(body []byte) (domain.VendorCreateResponse, error) {
	var parsed dokuCreateResponse
	if err := sonic.Unmarshal(body, &parsed); err != nil {
		return domain.VendorCreateResponse{}, err
	}
	return domain.VendorCreateResponse{
		VendorRefID: parsed.Response.Order.InvoiceNumber,
		Status:      domain.StatusPending,
		// Checkout v1 returns only a hosted link, never the raw QR or VA. The raw
		// instrument comes from the SNAP APIs (DOKU_QRIS, VA), so the link goes to PaymentURL.
		PaymentMethod: "CHECKOUT_LINK",
		PaymentURL:    parsed.Response.Payment.URL,
		ExpiresAt:     time.Now().Add(24 * time.Hour).Unix(),
	}, nil
}

// dokuDigest is the base64 SHA-256 of the request body. It is signed as the Digest
// component and must also be sent as the Digest header, or DOKU cannot verify the signature.
func dokuDigest(body []byte) string {
	digestSum := sha256.Sum256(body)
	return base64.StdEncoding.EncodeToString(digestSum[:])
}

func computeDOKUSignature(clientID, requestID, requestTS, target string, body []byte, secret string) string {
	digestB64 := dokuDigest(body)

	var sb strings.Builder
	sb.WriteString("Client-Id:")
	sb.WriteString(clientID)
	sb.WriteString("\nRequest-Id:")
	sb.WriteString(requestID)
	sb.WriteString("\nRequest-Timestamp:")
	sb.WriteString(requestTS)
	sb.WriteString("\nRequest-Target:")
	sb.WriteString(target)
	sb.WriteString("\nDigest:")
	sb.WriteString(digestB64)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(sb.String()))
	return "HMACSHA256=" + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func mapDOKUStatus(raw string) domain.TransactionStatus {
	switch strings.ToUpper(raw) {
	case "SUCCESS":
		return domain.StatusSuccess
	case "FAILED":
		return domain.StatusFailed
	case "EXPIRED":
		return domain.StatusExpired
	default:
		return domain.StatusPending
	}
}

func (c *Client) VerifyWebhook(headers map[string]string, rawBody []byte) error {
	if c.secretKey == "" {
		return fmt.Errorf("%w: doku secret key not configured", domain.ErrUnauthorized)
	}
	getHeader := func(name string) string {
		for k, v := range headers {
			if strings.EqualFold(k, name) {
				return v
			}
		}
		return ""
	}

	clientID := getHeader("Client-Id")
	reqID := getHeader("Request-Id")
	reqTS := getHeader("Request-Timestamp")
	sig := getHeader("Signature")
	if clientID == "" || reqID == "" || reqTS == "" || sig == "" {
		return fmt.Errorf("%w: missing doku signature headers", domain.ErrUnauthorized)
	}

	expected := computeDOKUSignature(clientID, reqID, reqTS, WebhookPath, rawBody, c.secretKey)
	if !security.ConstantTimeEqualString(expected, sig) {
		return fmt.Errorf("%w: invalid doku signature", domain.ErrUnauthorized)
	}
	return nil
}

func (c *Client) ParseWebhook(rawBody []byte) (domain.VendorWebhookEvent, error) {
	var parsed dokuWebhookPayload
	if err := sonic.Unmarshal(rawBody, &parsed); err != nil {
		return domain.VendorWebhookEvent{}, err
	}
	return domain.VendorWebhookEvent{
		VendorCode:  "DOKU",
		VendorRefID: parsed.Order.InvoiceNumber,
		OrderID:     parsed.Order.InvoiceNumber,
		Status:      mapDOKUStatus(parsed.Transaction.Status),
		PaidAmount:  parsed.Order.Amount,
		RawPayload:  rawBody,
	}, nil
}
