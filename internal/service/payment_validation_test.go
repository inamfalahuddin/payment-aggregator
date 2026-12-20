package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"payment-aggregator/internal/domain"

	"github.com/google/uuid"
)

// wantValidationError also turns a panic into a failure: the services below have no router
// or repository, so reaching one means the input was not rejected in time.
func wantValidationError(t *testing.T, call func() error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("not rejected before the vendor or database is used: %v", r)
		}
	}()
	if err := call(); !errors.Is(err, domain.ErrValidation) {
		t.Errorf("want ErrValidation, got %v", err)
	}
}

// A value the database cannot store must be refused first. Otherwise the vendor creates a
// payment that we have no record of.
func TestCreatePayment_UnstorableInputIsRejectedBeforeVendor(t *testing.T) {
	cases := map[string]func(*CreatePaymentInput){
		"order_id too long":      func(in *CreatePaymentInput) { in.OrderID = strings.Repeat("x", 65) },
		"order_id with NUL":      func(in *CreatePaymentInput) { in.OrderID = "a\x00b" },
		"order_id invalid UTF-8": func(in *CreatePaymentInput) { in.OrderID = "a\xffb" },
		"channel too long":       func(in *CreatePaymentInput) { in.Channel = strings.Repeat("X", 33) },
		"channel with NUL":       func(in *CreatePaymentInput) { in.Channel = "QR\x00IS" },
		"currency too long":      func(in *CreatePaymentInput) { in.Currency = "RUPIAH" },
		"currency with NUL":      func(in *CreatePaymentInput) { in.Currency = "ID\x00" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			in := CreatePaymentInput{MerchantID: "mrc-1", OrderID: "ORD-1", Amount: 1000, Channel: "QRIS", Currency: "IDR"}
			change(&in)
			wantValidationError(t, func() error {
				_, err := NewPaymentService(nil, nil, nil).CreatePayment(context.Background(), in)
				return err
			})
		})
	}
}

// The limit counts characters, as the database does, not bytes.
func TestCheckText_CountsCharacters(t *testing.T) {
	if err := checkText("order_id", strings.Repeat("é", 64), 64); err != nil {
		t.Fatal(err)
	}
}

func TestRefundPayment_UnstorableReasonIsRejected(t *testing.T) {
	svc := NewPaymentService(nil, nil, nil)
	for name, reason := range map[string]string{"NUL": "a\x00b", "invalid UTF-8": "a\xffb"} {
		t.Run(name, func(t *testing.T) {
			wantValidationError(t, func() error {
				_, err := svc.RefundPayment(context.Background(), "mrc-1", uuid.New(), 100, reason)
				return err
			})
			wantValidationError(t, func() error {
				_, err := svc.AdminRefundPayment(context.Background(), uuid.New(), 100, reason)
				return err
			})
		})
	}
}
