package manjo

import (
	"fmt"
	"strconv"
	"strings"

	"payment-aggregator/internal/domain"
)

// qrisChannel is the only channel this module supports.
const qrisChannel = "QRIS"

type accessTokenResponse struct {
	AccessToken     string `json:"accessToken"`
	ExpiresIn       string `json:"expiresIn"`
	ResponseCode    string `json:"responseCode"`
	ResponseMessage string `json:"responseMessage"`
}

type amount struct {
	Value    string `json:"value,omitempty"`
	Currency string `json:"currency,omitempty"`
}

type qrGenerateRequest struct {
	PartnerReferenceNo string `json:"partnerReferenceNo"`
	Amount             amount `json:"amount"`
	FeeAmount          amount `json:"feeAmount"`
	MerchantID         string `json:"merchantId"`
}

type qrGenerateResponse struct {
	ResponseCode    string `json:"responseCode"`
	ResponseMessage string `json:"responseMessage"`
	QRContent       string `json:"qrContent"`
	ReferenceNo     string `json:"referenceNo"`
}

type refundRequest struct {
	MerchantID          string `json:"merchantId"`
	OriginalReferenceNo string `json:"originalReferenceNo"`
	PartnerRefundNo     string `json:"partnerRefundNo"`
	RefundAmount        amount `json:"refundAmount"`
	Reason              string `json:"reason"`
}

type refundResponse struct {
	ResponseCode    string `json:"responseCode"`
	ResponseMessage string `json:"responseMessage"`
}

type notifyPayload struct {
	OriginalReferenceNo        string `json:"originalReferenceNo"`
	OriginalPartnerReferenceNo string `json:"originalPartnerReferenceNo"`
	LatestTransactionStatus    string `json:"latestTransactionStatus"`
	Amount                     amount `json:"amount"`
}

// amountObj formats minor-unit-free IDR amounts as SNAP expects ("150000.00").
func amountObj(value int64, currency string) amount {
	return amount{Value: fmt.Sprintf("%d.00", value), Currency: currency}
}

func toQRGenerateRequest(req domain.VendorCreateRequest, merchantID string) qrGenerateRequest {
	return qrGenerateRequest{
		PartnerReferenceNo: req.OrderID,
		Amount:             amountObj(req.Amount, req.Currency),
		FeeAmount:          amount{},
		MerchantID:         merchantID,
	}
}

// checkChannel rejects any channel other than QRIS before a request is sent.
func checkChannel(channel string) error {
	if !strings.EqualFold(channel, qrisChannel) {
		return fmt.Errorf("%w: manjo supports only channel %s, got %q", domain.ErrValidation, qrisChannel, channel)
	}
	return nil
}

// parseAmountValue reads a SNAP amount value such as "150000.00".
func parseAmountValue(raw string) (int64, error) {
	whole, _, _ := strings.Cut(raw, ".")
	return strconv.ParseInt(whole, 10, 64)
}

// mapManjoStatus maps latestTransactionStatus codes to the domain status,
// following the same codes the backbone uses for SNAP notifications.
func mapManjoStatus(code string) domain.TransactionStatus {
	switch code {
	case "00":
		return domain.StatusSuccess
	case "05":
		return domain.StatusCancelled
	case "06":
		return domain.StatusFailed
	default:
		return domain.StatusPending
	}
}

// SupportsChannel implements domain.ChannelChecker.
func (c *Client) SupportsChannel(code string) bool { return strings.EqualFold(code, qrisChannel) }
