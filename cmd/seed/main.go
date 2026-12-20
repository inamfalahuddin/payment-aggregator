// Command seed creates one development merchant so the API can be called locally.
// It is safe to run again: an existing merchant is left alone.
//
// Environment:
//
//	DB_PRIMARY_DSN    target database (postgres directly, not pgbouncer).
//	AES_MASTER_KEY_HEX  must be the same key the api and worker use, because the
//	                  HMAC secret is stored encrypted with it.
//
// The API key and HMAC secret are printed only when the merchant is created.
// Run `migrate up` first.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"payment-aggregator/internal/security"

	"github.com/jackc/pgx/v5"
)

const (
	devMerchantID   = "MRC-DEV-0001"
	devMerchantName = "Merchant Dev Lokal"
)

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	dsn := os.Getenv("DB_PRIMARY_DSN")
	if dsn == "" {
		return errors.New("DB_PRIMARY_DSN is not set")
	}
	key, err := hex.DecodeString(os.Getenv("AES_MASTER_KEY_HEX"))
	if err != nil || len(key) != 32 {
		return errors.New("AES_MASTER_KEY_HEX must be 64 hex characters")
	}

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(ctx)

	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM merchants.accounts WHERE id = $1)`, devMerchantID).Scan(&exists); err != nil {
		return fmt.Errorf("check merchant: %w (run `migrate up` first?)", err)
	}

	var created *credentials
	if !exists {
		apiKey, err := randomHex("pk_dev_", 24)
		if err != nil {
			return err
		}
		secret, err := randomHex("", 32)
		if err != nil {
			return err
		}
		enc, err := security.EncryptAES256GCM(key, []byte(secret))
		if err != nil {
			return fmt.Errorf("encrypt hmac secret: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO merchants.accounts
			(id, name, api_key, hmac_secret_enc, status, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'ACTIVE', now(), now())`,
			devMerchantID, devMerchantName, apiKey, enc); err != nil {
			return fmt.Errorf("insert merchant: %w", err)
		}
		created = &credentials{apiKey: apiKey, secret: secret}
	}

	// Balances and networks are added even for an existing merchant, so a partial earlier run is completed.
	if _, err := tx.Exec(ctx, `INSERT INTO merchants.balances (merchant_id) VALUES ($1) ON CONFLICT DO NOTHING`, devMerchantID); err != nil {
		return fmt.Errorf("insert balances: %w", err)
	}
	// channel_code '' means every channel of the vendor. Only vendors marked enabled are linked.
	if _, err := tx.Exec(ctx, `INSERT INTO merchants.payment_networks (merchant_id, vendor_code, channel_code)
		SELECT $1, code, '' FROM public.vendors WHERE enabled
		ON CONFLICT DO NOTHING`, devMerchantID); err != nil {
		return fmt.Errorf("insert payment networks: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if created != nil {
		fmt.Printf("created merchant %s\n  API key:     %s\n  HMAC secret: %s\n", devMerchantID, created.apiKey, created.secret)
	} else {
		fmt.Printf("merchant %s already exists; nothing to create\n", devMerchantID)
	}
	return nil
}

type credentials struct{ apiKey, secret string }

// randomHex returns prefix followed by n random bytes in hex.
func randomHex(prefix string, n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}
