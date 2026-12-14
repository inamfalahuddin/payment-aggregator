package service

import (
	"context"
	"errors"
	"testing"

	"payment-aggregator/internal/domain"
)

// The router, registry and repository are nil on purpose. An invalid callback_url must be
// rejected before any of them is used, so these tests also prove no vendor is called.
func TestCreatePayment_InvalidCallbackURLIsRejectedBeforeVendor(t *testing.T) {
	svc := NewPaymentService(nil, nil, nil)

	cases := map[string]string{
		"plain http in production": "http://merchant.example/cb",
		"localhost":                "https://localhost/cb",
		"private address":          "https://10.0.0.5/cb",
		"not a url scheme":         "ftp://merchant.example/cb",
	}
	for name, url := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := svc.CreatePayment(context.Background(), CreatePaymentInput{
				MerchantID:  "mrc-1",
				OrderID:     "ORD-1",
				Amount:      100000,
				Channel:     "QRIS",
				CallbackURL: url,
			})
			if !errors.Is(err, domain.ErrValidation) {
				t.Fatalf("want ErrValidation, got %v", err)
			}
		})
	}
}

func TestCreatePayment_HTTPCallbackAllowedOnlyWhenConfigured(t *testing.T) {
	svc := NewPaymentService(nil, nil, nil).WithAllowHTTPCallback(false)
	_, err := svc.CreatePayment(context.Background(), CreatePaymentInput{
		OrderID: "ORD-1", Amount: 100000, Channel: "QRIS", CallbackURL: "http://merchant.example/cb",
	})
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("http must be refused when not allowed, got %v", err)
	}
}
