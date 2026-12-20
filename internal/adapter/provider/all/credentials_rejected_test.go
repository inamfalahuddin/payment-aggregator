package all_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"payment-aggregator/internal/adapter/provider/doku/nonsnap"
	"payment-aggregator/internal/adapter/provider/manjo"
	"payment-aggregator/internal/adapter/provider/midtrans"
	"payment-aggregator/internal/adapter/provider/xendit"
	"payment-aggregator/internal/domain"
)

type creator interface {
	CreatePayment(context.Context, domain.VendorCreateRequest) (domain.VendorCreateResponse, error)
}

// A vendor that refuses our credentials is our problem, not the merchant's: the merchant
// must not get a validation error, and the router must be free to try the next vendor.
func TestRejectedCredentialsAreNotAMerchantError(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	vendors := map[string]func(url string) creator{
		"xendit":   func(u string) creator { return xendit.NewClient(u, "k", "t", time.Second, 1) },
		"midtrans": func(u string) creator { return midtrans.NewClient(u, "k", time.Second, 1) },
		"doku":     func(u string) creator { return nonsnap.NewClient(u, "id", "k", time.Second, 1) },
		"manjo": func(u string) creator {
			c, err := manjo.NewClient(u, "id", "k", "M-1", keyPEM, time.Second, 1)
			if err != nil {
				t.Fatal(err)
			}
			return c
		},
	}
	want := map[int]error{
		http.StatusUnauthorized: domain.ErrVendorUnavailable,
		http.StatusForbidden:    domain.ErrVendorUnavailable,
		http.StatusBadRequest:   domain.ErrValidation,
	}
	for name, build := range vendors {
		for status, wantErr := range want {
			t.Run(name+"/"+http.StatusText(status), func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{}`))
				}))
				defer srv.Close()
				_, err := build(srv.URL).CreatePayment(context.Background(), domain.VendorCreateRequest{
					TransactionID: "tx-1", OrderID: "ord-1", Amount: 1000, Currency: "IDR", Channel: "QRIS",
				})
				if !errors.Is(err, wantErr) {
					t.Errorf("err = %v, want %v", err, wantErr)
				}
			})
		}
	}
}
