package xendit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
)

// The invoice page must offer only the method the merchant asked for. Without
// payment_methods Xendit shows every method that is active on the account.
func TestCreatePaymentRestrictsInvoiceToChannel(t *testing.T) {
	cases := []struct {
		channel string
		want    any // nil: the field must be absent
	}{
		{"VA_BCA", []any{"BCA"}},
		{"VA_MANDIRI", []any{"MANDIRI"}},
		{" va_bni ", []any{"BNI"}},
		{"QRIS", []any{"QRIS"}},
		// Not a method Xendit knows: leave the choice to the invoice page.
		{"VA_NOSUCHBANK", nil},
		{"CHECKOUT", nil},
	}
	for _, tc := range cases {
		t.Run(tc.channel, func(t *testing.T) {
			var got map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Errorf("decode request: %v", err)
				}
				_, _ = w.Write([]byte(`{"id":"inv-1","status":"PENDING","invoice_url":"https://checkout.example/inv-1"}`))
			}))
			defer srv.Close()

			c := NewClient(srv.URL, "key", "token", 5*time.Second, 2)
			if _, err := c.CreatePayment(context.Background(), domain.VendorCreateRequest{
				OrderID: "ord-1", Amount: 15000, Currency: "IDR", Channel: tc.channel,
			}); err != nil {
				t.Fatalf("CreatePayment: %v", err)
			}
			if !reflect.DeepEqual(got["payment_methods"], tc.want) {
				t.Errorf("payment_methods = %v, want %v", got["payment_methods"], tc.want)
			}
		})
	}
}
