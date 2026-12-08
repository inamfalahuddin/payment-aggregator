package manjo

import (
	"testing"

	"payment-aggregator/internal/domain"
)

func TestAmountObj_SNAPFormat(t *testing.T) {
	a := amountObj(150000, "IDR")
	if a.Value != "150000.00" || a.Currency != "IDR" {
		t.Fatalf("unexpected amount: %+v", a)
	}
}

func TestMapManjoStatus(t *testing.T) {
	cases := map[string]domain.TransactionStatus{
		"00": domain.StatusSuccess,
		"01": domain.StatusPending,
		"05": domain.StatusCancelled,
		"06": domain.StatusFailed,
		"99": domain.StatusPending,
	}
	for code, want := range cases {
		if got := mapManjoStatus(code); got != want {
			t.Errorf("%s: want %s, got %s", code, want, got)
		}
	}
}

func TestParseWebhook_ReadsOriginalRefsAndAmount(t *testing.T) {
	keyPEM, _ := testKeyPEM(t)
	c, _ := NewClient("https://api.example.test", "client-1", "secret", "M-1", keyPEM, 1, 1)
	ev, err := c.ParseWebhook([]byte(`{"originalReferenceNo":"REF-1","originalPartnerReferenceNo":"ord-1","latestTransactionStatus":"00","amount":{"value":"150000.00","currency":"IDR"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if ev.VendorRefID != "REF-1" || ev.OrderID != "ord-1" || ev.Status != domain.StatusSuccess || ev.PaidAmount != 150000 {
		t.Fatalf("unexpected event: %+v", ev)
	}
}
