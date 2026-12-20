package qris

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/resilience"
)

// script answers each DOKU path with a fixed body and records what was sent.
type script struct {
	answers map[string]string
	sent    map[string][]map[string]any
	extIDs  []string
}

func scripted(t *testing.T, answers map[string]string) (*Client, *script) {
	t.Helper()
	c, _, srv := newTestClient(t)
	s := &script{answers: answers, sent: map[string][]map[string]any{}}
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathToken {
			_, _ = io.WriteString(w, `{"responseCode":"2007300","accessToken":"t","expiresIn":900}`)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.sent[r.URL.Path] = append(s.sent[r.URL.Path], body)
		s.extIDs = append(s.extIDs, r.Header.Get("X-EXTERNAL-ID"))
		_, _ = io.WriteString(w, s.answers[r.URL.Path])
	})
	return c, s
}

func queryAnswer(status string) string {
	return `{"responseCode":"2005100","latestTransactionStatus":"` + status + `","additionalInfo":{"approvalCode":"A-1"}}`
}

var ref = domain.VendorPaymentRef{VendorRefID: "tx-1", ReferenceNo: "DOKU-1"}

func TestCreatePayment_ReturnsDOKUReference(t *testing.T) {
	c, _, _ := newTestClient(t)
	resp, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{TransactionID: "tx-1", Amount: 1000, Currency: "IDR"})
	if err != nil || resp.ReferenceNo != "DOKU-1" {
		t.Fatalf("ReferenceNo = %q, %v; want DOKU-1", resp.ReferenceNo, err)
	}
}

func TestQuery_SendsDOKUReference(t *testing.T) {
	c, s := scripted(t, map[string]string{pathQRQuery: queryAnswer("00")})
	if _, err := c.GetPaymentStatus(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if got := s.sent[pathQRQuery][0]["originalReferenceNo"]; got != "DOKU-1" {
		t.Errorf("originalReferenceNo = %v, want DOKU-1", got)
	}
}

func TestQuery_UnknownTransactionIsNotFound(t *testing.T) {
	c, _ := scripted(t, map[string]string{pathQRQuery: `{"responseCode":"4045101","responseMessage":"Transaction Not Found"}`})
	if _, err := c.GetPaymentStatus(context.Background(), ref); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestCancel(t *testing.T) {
	cases := map[string]struct {
		answer string
		want   error
	}{
		"cancelled":       {`{"responseCode":"2007700"}`, nil},
		"already expired": {`{"responseCode":"4007700","responseMessage":"QR is Expired"}`, nil},
		"already paid":    {`{"responseCode":"4037715","responseMessage":"Transaction Not Permitted"}`, domain.ErrInvalidStateTransition},
		"other rejection": {`{"responseCode":"4007701","responseMessage":"Invalid Field Format"}`, domain.ErrValidation},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, s := scripted(t, map[string]string{pathQRExpire: tc.answer})
			if err := c.CancelPayment(context.Background(), ref); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			sent := s.sent[pathQRExpire][0]
			if sent["partnerReferenceNo"] != "tx-1" || sent["referenceNo"] != "DOKU-1" || sent["merchantId"] != "MERCH-1" {
				t.Errorf("sent = %v", sent)
			}
		})
	}
}

func refundReq(resumed bool, prior int64) domain.VendorRefundRequest {
	return domain.VendorRefundRequest{VendorPaymentRef: ref, RefundNo: "refund-1", Amount: 500, Reason: "r", Resumed: resumed, AlreadyRefunded: prior}
}

func TestRefund_SendsApprovalCodeAndAStableNumber(t *testing.T) {
	c, s := scripted(t, map[string]string{pathQRQuery: queryAnswer("00"), pathQRRefund: `{"responseCode":"2007800"}`})
	for range 2 {
		if err := c.RefundPayment(context.Background(), refundReq(false, 0)); err != nil {
			t.Fatal(err)
		}
	}
	a, b := s.sent[pathQRRefund][0], s.sent[pathQRRefund][1]
	if info, _ := a["additionalInfo"].(map[string]any); info["approvalCode"] != "A-1" {
		t.Errorf("additionalInfo = %v, want approvalCode A-1", a["additionalInfo"])
	}
	if a["partnerRefundNo"] != b["partnerRefundNo"] || a["partnerRefundNo"] == "" {
		t.Errorf("partnerRefundNo changed between tries: %v, %v", a["partnerRefundNo"], b["partnerRefundNo"])
	}
	seen := map[string]bool{}
	for _, id := range s.extIDs {
		if seen[id] {
			t.Errorf("X-EXTERNAL-ID %s used twice", id)
		}
		seen[id] = true
	}
}

// A retried refund must end in exactly one of: done, rejected, still unknown.
func TestRefund_ResumeOutcomes(t *testing.T) {
	const conflict, notPermitted, ok = `{"responseCode":"4097800"}`, `{"responseCode":"4037815"}`, `{"responseCode":"2007800"}`
	cases := []struct {
		name, status, answer string
		resumed              bool
		prior                int64
		want                 string
	}{
		{"first try was processed", "04", notPermitted, true, 0, "done"},
		{"first try never arrived", "00", ok, true, 0, "done"},
		{"duplicate number after an earlier partial refund", "04", conflict, true, 100, "done"},
		{"rejected after an earlier partial refund", "04", notPermitted, true, 100, "unknown"},
		{"rejected and nothing refunded", "00", notPermitted, true, 0, "rejected"},
		{"first try rejected", "00", notPermitted, false, 0, "rejected"},
		{"first try conflict", "00", conflict, false, 0, "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := scripted(t, map[string]string{pathQRQuery: queryAnswer(tc.status), pathQRRefund: tc.answer})
			err := c.RefundPayment(context.Background(), refundReq(tc.resumed, tc.prior))
			got := "rejected"
			if err == nil {
				got = "done"
			} else if resilience.IsTransient(err) {
				got = "unknown"
			}
			if got != tc.want {
				t.Fatalf("outcome = %s (%v), want %s", got, err, tc.want)
			}
		})
	}
}

func TestRefund_FailedLookupWhenResumingStaysUnknown(t *testing.T) {
	c, _ := scripted(t, map[string]string{pathQRQuery: `{"responseCode":"4005102","responseMessage":"Invalid Mandatory Field"}`})
	if err := c.RefundPayment(context.Background(), refundReq(true, 0)); !resilience.IsTransient(err) {
		t.Errorf("resumed: %v, want a transient error", err)
	}
	if err := c.RefundPayment(context.Background(), refundReq(false, 0)); err == nil || resilience.IsTransient(err) {
		t.Errorf("first try: %v, want a definite error because nothing was sent", err)
	}
}

func TestRefund_LongReasonStaysValidUTF8(t *testing.T) {
	c, s := scripted(t, map[string]string{pathQRQuery: queryAnswer("00"), pathQRRefund: `{"responseCode":"2007800"}`})
	req := refundReq(false, 0)
	req.Reason = strings.Repeat("é", 300)
	if err := c.RefundPayment(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := s.sent[pathQRRefund][0]["reason"]; got != strings.Repeat("é", 256) {
		t.Errorf("reason has %d characters", len([]rune(got.(string))))
	}
}
