package nonsnap

import "testing"

// DOKU's success body carries a "uuid" number larger than uint64. Parsing must still
// succeed: the call is already done and recorded as SUCCESS, so a parse error here would
// drop the transaction. Body shape copied from the sandbox response (values shortened).
func TestFromDOKUCreateResponse_LargeNumericUUIDStillParses(t *testing.T) {
	body := []byte(`{"message":["SUCCESS"],"response":{"order":{"amount":"15000","invoice_number":"ord-e2e-1","currency":"IDR","session_id":"06aa"},"payment":{"payment_due_date":60,"token_id":"tok1","url":"https://staging.doku.com/checkout-link-v2/tok1","expired_datetime":"2026-12-08T16:16:18Z"},"additional_info":{"origin":{"product":"CHECKOUT"}},"uuid":2225261208221618754107188870295538024335,"headers":{"request_id":"r1","signature":"HMACSHA256=x","date":"2026-12-08T15:16:18Z","client_id":"BRN"}}}`)

	got, err := fromDOKUCreateResponse(body)
	if err != nil {
		t.Fatalf("fromDOKUCreateResponse: %v", err)
	}
	if got.VendorRefID != "ord-e2e-1" {
		t.Errorf("VendorRefID = %q, want ord-e2e-1", got.VendorRefID)
	}
	if got.PaymentURL != "https://staging.doku.com/checkout-link-v2/tok1" {
		t.Errorf("PaymentURL = %q", got.PaymentURL)
	}
	if got.PaymentCode != "" {
		t.Errorf("PaymentCode = %q, want empty: a checkout link is not a payment code", got.PaymentCode)
	}
	if got.PaymentMethod != "CHECKOUT_LINK" {
		t.Errorf("PaymentMethod = %q, want CHECKOUT_LINK", got.PaymentMethod)
	}
}
