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
