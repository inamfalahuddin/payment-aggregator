package doku

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// create generates TX-1 and returns DOKU's referenceNo.
func (h *harness) create() string {
	h.t.Helper()
	r := h.post(pathGenerate, generateBody)
	r.want(h.t, "2004700", msgSuccess)
	return r.body["referenceNo"].(string)
}

// pay marks TX-1 as paid and returns its approvalCode.
func (h *harness) pay() string {
	h.t.Helper()
	r := h.send("POST", "/__mock/qris/TX-1/pay", "", nil)
	if r.status != 200 {
		h.t.Fatalf("pay: %d %v", r.status, r.body)
	}
	return r.body["approvalCode"].(string)
}

func queryBody(ref string) string {
	return fmt.Sprintf(`{"originalReferenceNo":"%s","originalPartnerReferenceNo":"TX-1","serviceCode":"47","merchantId":"MOCK-MERCHANT"}`, ref)
}

func refundBody(value, approval string) string {
	return fmt.Sprintf(`{"originalPartnerReferenceNo":"TX-1","partnerRefundNo":"R-1","merchantId":"MOCK-MERCHANT",`+
		`"refundAmount":{"value":"%s","currency":"IDR"},"reason":"test","additionalInfo":{"approvalCode":"%s"}}`, value, approval)
}

func expireBody(ref string) string {
	return fmt.Sprintf(`{"partnerReferenceNo":"TX-1","referenceNo":"%s","merchantId":"MOCK-MERCHANT"}`, ref)
}

func (h *harness) wantStatus(ref, status, desc string) reply {
	h.t.Helper()
	r := h.post(pathQuery, queryBody(ref))
	r.want(h.t, "2005100", msgSuccess)
	if r.body["latestTransactionStatus"] != status || r.body["transactionStatusDesc"] != desc {
		h.t.Fatalf("status = %v %v, want %s %s", r.body["latestTransactionStatus"], r.body["transactionStatusDesc"], status, desc)
	}
	return r
}

func TestQuery_ContractPendingThenPaid(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	r := h.wantStatus(ref, "03", "Pending")
	wantKeys(t, r.body, "responseCode responseMessage originalReferenceNo originalPartnerReferenceNo serviceCode "+
		"latestTransactionStatus transactionStatusDesc paidTime amount feeAmount additionalInfo")
	wantKeys(t, r.body["amount"], "value currency")
	wantKeys(t, r.body["feeAmount"], "value currency")
	wantKeys(t, r.body["additionalInfo"], "approvalCode convenienceFee issuerId issuerName terminalId customerName")

	approval := h.pay()
	r = h.wantStatus(ref, "00", "Success")
	if r.body["paidTime"] != "2026-12-20T10:00:00+07:00" {
		t.Errorf("paidTime = %v", r.body["paidTime"])
	}
	if got := r.body["additionalInfo"].(map[string]any)["approvalCode"]; got != approval {
		t.Errorf("approvalCode = %v, want %s", got, approval)
	}
}

func TestQuery_Rejections(t *testing.T) {
	h := newHarness(t)
	h.post(pathQuery, queryBody("1")).want(t, "4045101", "Transaction Not Found")
	h.create()
	h.post(pathQuery, queryBody("1")).want(t, "4045101", "Transaction Not Found")
	h.post(pathQuery, queryBody("")).want(t, "4005102", "Invalid Mandatory Field (originalReferenceNo)")
}

func TestQuery_ExpiresByTime(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	h.now = h.now.Add(24 * time.Hour)
	h.token = h.getToken().body["accessToken"].(string)
	h.wantStatus(ref, "05", "Canceled")
	if r := h.send("POST", "/__mock/qris/TX-1/pay", "", nil); r.status != 409 {
		t.Errorf("paying an expired QR: %d, want 409", r.status)
	}
}

func TestQuery_FailedPayment(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	h.send("POST", "/__mock/qris/TX-1/fail", "", nil)
	h.wantStatus(ref, "06", "Failed")
}

func TestRefund_Contract(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	h.post(pathRefund, refundBody("15000.00", "x")).want(t, "4037815", "Transaction Not Permitted")
	approval := h.pay()
	h.post(pathRefund, refundBody("15000.00", "")).want(t, "4007802", "Invalid Mandatory Field (additionalInfo.approvalCode)")
	h.post(pathRefund, refundBody("15000.00", "wrong")).want(t, "4007801", "Invalid Field Format (additionalInfo.approvalCode)")
	h.post(pathRefund, refundBody("0.00", approval)).want(t, "4007801", "Invalid Field Format (refundAmount.value)")
	h.post(pathRefund, refundBody("15001.00", approval)).want(t, "4037802", "Exceeds Transaction Amount Limit")

	r := h.post(pathRefund, refundBody("5000.00", approval))
	r.want(t, "2007800", msgSuccess)
	wantKeys(t, r.body, "responseCode responseMessage originalReferenceNo originalPartnerReferenceNo refundNo partnerRefundNo refundAmount refundTime")
	h.wantStatus(ref, "04", "Refunded")
	// The same partnerRefundNo is a duplicate; a new one may refund what is left.
	h.post(pathRefund, refundBody("5000.00", approval)).want(t, "4097800", "Conflict")
	second := strings.Replace(refundBody("10001.00", approval), "R-1", "R-2", 1)
	h.post(pathRefund, second).want(t, "4037802", "Exceeds Transaction Amount Limit")
	h.post(pathRefund, strings.Replace(second, "10001.00", "10000.00", 1)).want(t, "2007800", msgSuccess)
}

func TestExpire_Contract(t *testing.T) {
	h := newHarness(t)
	h.post(pathExpire, expireBody("1")).want(t, "4047701", "QR Transaction Not Found")
	ref := h.create()
	r := h.post(pathExpire, expireBody(ref))
	r.want(t, "2007700", msgSuccess)
	wantKeys(t, r.body, "responseCode responseMessage partnerReferenceNo referenceNo expiredDate")
	h.wantStatus(ref, "05", "Canceled")
	h.post(pathExpire, expireBody(ref)).want(t, "4007700", "QR is Expired")
}

func TestExpire_PaidIsNotPermitted(t *testing.T) {
	h := newHarness(t)
	ref := h.create()
	h.pay()
	h.post(pathExpire, expireBody(ref)).want(t, "4037715", "Transaction Not Permitted")
}
