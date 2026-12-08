package midtrans

import (
	"errors"
	"testing"

	"payment-aggregator/internal/domain"
)

func TestMapMidtransStatus(t *testing.T) {
	cases := []struct {
		raw, fraud string
		want       domain.TransactionStatus
	}{
		{"settlement", "", domain.StatusSuccess},
		{"capture", "accept", domain.StatusSuccess},
		{"capture", "challenge", domain.StatusPending},
		{"pending", "", domain.StatusPending},
		{"expire", "", domain.StatusExpired},
		{"deny", "", domain.StatusFailed},
		{"cancel", "", domain.StatusCancelled},
		{"refund", "", domain.StatusRefunded},
		{"partial_refund", "", domain.StatusPartiallyRefunded},
		{"unknown_thing", "", domain.StatusPending},
	}
	for _, c := range cases {
		if got := mapMidtransStatus(c.raw, c.fraud); got != c.want {
			t.Errorf("%s/%s: want %s, got %s", c.raw, c.fraud, c.want, got)
		}
	}
}

func TestToChargePayload_QRISOnly(t *testing.T) {
	p, err := toChargePayload(domain.VendorCreateRequest{OrderID: "ord-1", Amount: 789000, Channel: "qris"})
	if err != nil {
		t.Fatal(err)
	}
	if p.PaymentType != "qris" || p.TransactionDetails.OrderID != "ord-1" || p.TransactionDetails.GrossAmount != 789000 {
		t.Fatalf("unexpected payload: %+v", p)
	}
	if p.QRIS == nil || p.QRIS.Acquirer != "gopay" {
		t.Fatalf("want qris acquirer gopay, got %+v", p.QRIS)
	}

	_, err = toChargePayload(domain.VendorCreateRequest{OrderID: "ord-2", Amount: 1, Channel: "VA_BCA"})
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("non-QRIS channel must be a validation error, got %v", err)
	}
}

func TestFromChargeResponse_UsesQRStringAsPaymentCode(t *testing.T) {
	body := []byte(`{"transaction_id":"tx-1","transaction_status":"pending","qr_string":"00020101021226"}`)
	res, err := fromChargeResponse(body)
	if err != nil {
		t.Fatal(err)
	}
	if res.VendorRefID != "tx-1" || res.PaymentCode != "00020101021226" || res.Status != domain.StatusPending {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestParseGrossAmount(t *testing.T) {
	got, err := parseGrossAmount("789000.00")
	if err != nil || got != 789000 {
		t.Fatalf("want 789000, got %d (%v)", got, err)
	}
}
