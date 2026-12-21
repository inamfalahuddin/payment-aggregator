// Command mock-doku serves a stand-in for DOKU's SNAP QRIS API. Development
// only: it never talks to DOKU and keeps its data in memory.
package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"payment-aggregator/internal/mock/doku"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run() error {
	if os.Getenv("APP_ENV") == "production" {
		return errors.New("mock-doku must not run in production")
	}
	pem, err := os.ReadFile(env("MOCK_DOKU_PUBLIC_KEY_PATH", ".mock/doku/doku_qris_public.pem"))
	if err != nil {
		return err
	}
	pub, err := doku.ParsePublicKey(pem)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr: env("MOCK_DOKU_ADDR", "127.0.0.1:8090"),
		Handler: doku.New(doku.Config{
			ClientID:     env("MOCK_DOKU_CLIENT_ID", "MOCK-CLIENT"),
			ClientSecret: env("MOCK_DOKU_CLIENT_SECRET", "mock-secret"),
			MerchantID:   env("MOCK_DOKU_MERCHANT_ID", "MOCK-MERCHANT"),
			PublicKey:    pub,
			CORSOrigins:  strings.Split(env("MOCK_DOKU_CORS_ORIGINS", "http://localhost:8080,http://127.0.0.1:8080"), ","),
			Logf:         log.Printf,
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("mock-doku listening on %s", srv.Addr)
	return srv.ListenAndServe()
}
