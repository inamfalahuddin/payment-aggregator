//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/channel"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/service"

	"github.com/jackc/pgx/v5/pgxpool"
)

// vlogVendor is a payment vendor whose create call answers with a fixed error,
// or succeeds when err is nil.
type vlogVendor struct {
	code string
	err  error
}

func (v vlogVendor) Code() string { return v.code }
func (v vlogVendor) CreatePayment(context.Context, domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	if v.err != nil {
		return domain.VendorCreateResponse{}, v.err
	}
	return domain.VendorCreateResponse{VendorRefID: "vlog-ref", Status: domain.StatusPending, PaymentCode: "8808"}, nil
}
func (v vlogVendor) GetPaymentStatus(context.Context, domain.VendorPaymentRef) (domain.TransactionStatus, error) {
	return "", nil
}
func (v vlogVendor) CancelPayment(context.Context, domain.VendorPaymentRef) error                { return nil }
func (v vlogVendor) RefundPayment(context.Context, domain.VendorRefundRequest) error { return nil }
func (v vlogVendor) VerifyWebhook(map[string]string, []byte) error              { return nil }
func (v vlogVendor) ParseWebhook([]byte) (domain.VendorWebhookEvent, error) {
	return domain.VendorWebhookEvent{}, nil
}

// TestVendorCallLog checks that a payment the vendor rejects is kept as FAILED,
// and that every vendor call, successful or not, lands in that vendor's schema.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000011 applied.
func TestVendorCallLog(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	logs := postgres.NewVendorCallLogRepository(pool)

	t.Run("schema is created and safe to repeat", func(t *testing.T) {
		for i := 0; i < 2; i++ {
			if err := logs.EnsureSchema(ctx, "MANJO"); err != nil {
				t.Fatalf("ensure schema attempt %d: %v", i+1, err)
			}
		}
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass('vendor_manjo.logs_transaction') IS NOT NULL`).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Fatal("vendor_manjo.logs_transaction must exist after EnsureSchema")
		}
	})

	t.Run("invalid vendor code is refused before SQL", func(t *testing.T) {
		if err := logs.EnsureSchema(ctx, "MANJO; DROP TABLE transactions"); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("want validation error, got %v", err)
		}
	})

	t.Run("rejected payment is stored as FAILED and logged", func(t *testing.T) {
		orderID := fmt.Sprintf("ord-vlog-fail-%d", time.Now().UnixNano())
		t.Cleanup(func() { cleanupVendorLogRows(t, pool, orderID) })

		rejection := errors.New("manjo: amount below minimum")
		svc := newVlogService(t, pool, logs, vlogVendor{code: "MANJO", err: rejection})

		_, err := svc.CreatePayment(ctx, vlogInput(orderID))
		if !errors.Is(err, rejection) {
			t.Fatalf("merchant must still receive the vendor error, got %v", err)
		}

		var status, vendorCode string
		if err := pool.QueryRow(ctx,
			`SELECT status, vendor_code FROM transaction.inbound WHERE order_id = $1`, orderID,
		).Scan(&status, &vendorCode); err != nil {
			t.Fatalf("failed payment was not stored: %v", err)
		}
		if status != string(domain.StatusFailed) || vendorCode != "MANJO" {
			t.Fatalf("stored transaction wrong: status=%s vendor=%s", status, vendorCode)
		}

		var logStatus, logErr string
		var attempt int
		if err := pool.QueryRow(ctx,
			`SELECT status, attempt, error_message FROM vendor_manjo.logs_transaction WHERE order_id = $1`, orderID,
		).Scan(&logStatus, &attempt, &logErr); err != nil {
			t.Fatalf("vendor call was not logged: %v", err)
		}
		if logStatus != domain.VendorCallFailed || attempt != 1 || logErr != rejection.Error() {
			t.Fatalf("vendor log wrong: status=%s attempt=%d error=%q", logStatus, attempt, logErr)
		}
	})

	t.Run("successful payment is stored and logged", func(t *testing.T) {
		orderID := fmt.Sprintf("ord-vlog-ok-%d", time.Now().UnixNano())
		t.Cleanup(func() { cleanupVendorLogRows(t, pool, orderID) })

		svc := newVlogService(t, pool, logs, vlogVendor{code: "MANJO"})
		tx, err := svc.CreatePayment(ctx, vlogInput(orderID))
		if err != nil {
			t.Fatalf("create payment: %v", err)
		}
		if tx.Status != domain.StatusPending {
			t.Fatalf("want PENDING, got %s", tx.Status)
		}

		var logStatus, refID string
		if err := pool.QueryRow(ctx,
			`SELECT status, vendor_ref_id FROM vendor_manjo.logs_transaction WHERE order_id = $1`, orderID,
		).Scan(&logStatus, &refID); err != nil {
			t.Fatalf("vendor call was not logged: %v", err)
		}
		if logStatus != domain.VendorCallSuccess || refID != "vlog-ref" {
			t.Fatalf("vendor log wrong: status=%s ref=%s", logStatus, refID)
		}
	})
}

func newVlogService(t *testing.T, pool *pgxpool.Pool, logs *postgres.VendorCallLogRepository, v domain.PaymentVendor) *service.PaymentService {
	// A listed channel without vendors uses the default vendor.
	mustExec(t, pool, `INSERT INTO channels (code, name, enabled) VALUES ('VA_BCA', 'test', false) ON CONFLICT DO NOTHING`)
	t.Helper()
	reg := vendor.NewRegistry(nil)
	reg.SetCallLogger(logs)
	reg.Register(v, 10)
	router := channel.NewRouter(postgres.NewChannelRepository(pool), reg, channel.NewHealth(3, 30*time.Second, nil), nil, 0)
	return service.NewPaymentService(postgres.NewPaymentRepository(pool, pool), reg, router)
}

func vlogInput(orderID string) service.CreatePaymentInput {
	return service.CreatePaymentInput{
		MerchantID:      "mrc-vlog-test",
		OrderID:         orderID,
		IdempotencyKey:  "idem-" + orderID,
		Amount:          15000,
		Currency:        "IDR",
		Channel:         "VA_BCA",
		PreferredVendor: "MANJO",
	}
}

func cleanupVendorLogRows(t *testing.T, pool *pgxpool.Pool, orderID string) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DELETE FROM vendor_manjo.logs_transaction WHERE order_id = $1`, orderID); err != nil {
		t.Logf("cleanup vendor logs: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM transaction.inbound WHERE order_id = $1`, orderID); err != nil {
		t.Logf("cleanup transactions: %v", err)
	}
}
