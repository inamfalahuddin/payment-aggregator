package midtrans

import (
	"fmt"
	"strings"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/bytedance/sonic"
)

// qrisChannel is the only payment channel this module supports (GoPay/QRIS).
const qrisChannel = "QRIS"

// qrisTTL is the instruction lifetime handed to the merchant. Midtrans does not
// return an expiry in the charge response, so this is a local default.
const qrisTTL = 24 * time.Hour

type chargePayload struct {
	PaymentType        string             `json:"payment_type"`
	TransactionDetails transactionDetails `json:"transaction_details"`
	QRIS               *qrisOptions       `json:"qris,omitempty"`
	CustomerDetails    *customerDetails   `json:"customer_details,omitempty"`
}

type transactionDetails struct {
	OrderID     string `json:"order_id"`
	GrossAmount int64  `json:"gross_amount"`
}

type qrisOptions struct {
	Acquirer string `json:"acquirer"`
}

type customerDetails struct {
	FirstName string `json:"first_name,omitempty"`
	Email     string `json:"email,omitempty"`
}

// chargeResponse covers the fields used from POST /v2/charge and GET /v2/{id}/status.
type chargeResponse struct {
	StatusCode        string `json:"status_code"`
	StatusMessage     string `json:"status_message"`
	TransactionID     string `json:"transaction_id"`
	OrderID           string `json:"order_id"`
	GrossAmount       string `json:"gross_amount"`
	PaymentType       string `json:"payment_type"`
	TransactionStatus string `json:"transaction_status"`
	FraudStatus       string `json:"fraud_status"`
	QRString          string `json:"qr_string"`
}

// notificationPayload is the HTTP notification body POSTed by Midtrans.
type notificationPayload struct {
	TransactionID     string `json:"transaction_id"`
	OrderID           string `json:"order_id"`
	StatusCode        string `json:"status_code"`
	GrossAmount       string `json:"gross_amount"`
	TransactionStatus string `json:"transaction_status"`
	FraudStatus       string `json:"fraud_status"`
	SignatureKey      string `json:"signature_key"`
}

// toChargePayload builds the QRIS charge body. Only the QRIS channel is accepted.
func toChargePayload(req domain.VendorCreateRequest) (chargePayload, error) {
	if !strings.EqualFold(req.Channel, qrisChannel) {
		return chargePayload{}, fmt.Errorf("%w: midtrans supports only channel %s, got %q", domain.ErrValidation, qrisChannel, req.Channel)
	}
	p := chargePayload{
		PaymentType:        "qris",
		TransactionDetails: transactionDetails{OrderID: req.OrderID, GrossAmount: req.Amount},
		QRIS:               &qrisOptions{Acquirer: "gopay"},
	}
	if req.CustomerName != "" || req.CustomerEmail != "" {
		p.CustomerDetails = &customerDetails{FirstName: req.CustomerName, Email: req.CustomerEmail}
	}
	return p, nil
}

// fromChargeResponse maps a charge response to the vendor-neutral result.
// The QR string is returned as the payment code.
func fromChargeResponse(body []byte) (domain.VendorCreateResponse, error) {
	var parsed chargeResponse
	if err := sonic.Unmarshal(body, &parsed); err != nil {
		return domain.VendorCreateResponse{}, err
	}
	return domain.VendorCreateResponse{
		VendorRefID:   parsed.TransactionID,
		Status:        mapMidtransStatus(parsed.TransactionStatus, parsed.FraudStatus),
		PaymentCode:   parsed.QRString,
		PaymentMethod: "QRIS",
		ExpiresAt:     time.Now().Add(qrisTTL).Unix(),
	}, nil
}

// mapMidtransStatus converts Midtrans transaction_status to the domain status.
// A "capture" is only success when the fraud check accepts it.
func mapMidtransStatus(raw, fraud string) domain.TransactionStatus {
	switch strings.ToLower(raw) {
	case "settlement":
		return domain.StatusSuccess
	case "capture":
		if strings.EqualFold(fraud, "accept") {
			return domain.StatusSuccess
		}
		return domain.StatusPending
	case "expire":
		return domain.StatusExpired
	case "deny", "failure":
		return domain.StatusFailed
	case "cancel":
		return domain.StatusCancelled
	case "refund":
		return domain.StatusRefunded
	case "partial_refund":
		return domain.StatusPartiallyRefunded
	default:
		return domain.StatusPending
	}
}

// SupportsChannel implements domain.ChannelChecker.
func (c *Client) SupportsChannel(code string) bool { return strings.EqualFold(code, qrisChannel) }
