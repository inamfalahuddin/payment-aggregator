package qris

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
)

// TestOneTransaction_DOKUQRIS runs one QRIS payment through DOKU: create it, check what was
// sent, check what came back, then read its status once it is paid.
func TestOneTransaction_DOKUQRIS(t *testing.T) {
	c, fake, _ := newTestClient(t)
	ctx := context.Background()

	const txID = "tx-doku-qris-1"
	created, err := c.CreatePayment(ctx, domain.VendorCreateRequest{
		TransactionID: txID,
		OrderID:       "ord-doku-1",
		Amount:        15000,
		Currency:      "IDR",
		Channel:       "QRIS",
	})
	if err != nil {
		t.Fatalf("create payment: %v", err)
	}

	// What DOKU received: the QR generate body.
	fake.mu.Lock()
	body := append([]byte(nil), fake.lastBody...)
	fake.mu.Unlock()

	var sent struct {
		PartnerReferenceNo string `json:"partnerReferenceNo"`
		Amount             struct {
			Value    string `json:"value"`
			Currency string `json:"currency"`
		} `json:"amount"`
		MerchantID     string `json:"merchantId"`
		TerminalID     string `json:"terminalId"`
		ValidityPeriod string `json:"validityPeriod"`
		AdditionalInfo struct {
			PostalCode string `json:"postalCode"`
			FeeType    string `json:"feeType"`
		} `json:"additionalInfo"`
	}
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("request body is not JSON: %v (%s)", err, body)
	}
	if sent.PartnerReferenceNo != txID {
		t.Errorf("partnerReferenceNo = %q, want %q", sent.PartnerReferenceNo, txID)
	}
	if sent.Amount.Value != "15000.00" || sent.Amount.Currency != "IDR" {
		t.Errorf("amount = %+v, want 15000.00 IDR", sent.Amount)
	}
	if sent.MerchantID != "MERCH-1" || sent.TerminalID != "TERM1" {
		t.Errorf("merchant/terminal = %s/%s, want MERCH-1/TERM1", sent.MerchantID, sent.TerminalID)
	}
	if sent.AdditionalInfo.PostalCode != "12345" || sent.AdditionalInfo.FeeType != "1" {
		t.Errorf("additionalInfo = %+v", sent.AdditionalInfo)
	}
	if sent.ValidityPeriod != qrValidity {
		t.Errorf("validityPeriod = %q, want %q", sent.ValidityPeriod, qrValidity)
	}

	// What we got back: the QR payload and our reference.
	if created.VendorRefID != txID {
		t.Errorf("VendorRefID = %q, want %q", created.VendorRefID, txID)
	}
	if created.Status != domain.StatusPending {
		t.Errorf("status after create = %s, want PENDING", created.Status)
	}
	if created.PaymentCode != "000201QRIS" {
		t.Errorf("PaymentCode = %q, want the qrContent from DOKU", created.PaymentCode)
	}
	if created.ExpiresAt <= time.Now().Unix() {
		t.Errorf("ExpiresAt = %d is not in the future", created.ExpiresAt)
	}

	// Once the customer pays, the status query reports success.
	status, err := c.GetPaymentStatus(ctx, domain.VendorPaymentRef{VendorRefID: created.VendorRefID})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status != domain.StatusSuccess {
		t.Errorf("status after payment = %s, want SUCCESS", status)
	}
}
