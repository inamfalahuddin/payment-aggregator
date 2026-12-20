//go:build integration

package integration_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	vendor "payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/resilience"
	"payment-aggregator/internal/service"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

// opsVendor is a vendor whose status and refund answers the test decides.
type opsVendor struct {
	code      string
	retrySafe bool
	status    func(ref domain.VendorPaymentRef) (domain.TransactionStatus, error)
	refund    func(req domain.VendorRefundRequest) error
}

func (v *opsVendor) Code() string { return v.code }
func (v *opsVendor) CreatePayment(context.Context, domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	return domain.VendorCreateResponse{}, nil
}
func (v *opsVendor) GetPaymentStatus(_ context.Context, ref domain.VendorPaymentRef) (domain.TransactionStatus, error) {
	return v.status(ref)
}
func (v *opsVendor) CancelPayment(context.Context, domain.VendorPaymentRef) error { return nil }
func (v *opsVendor) RefundPayment(_ context.Context, req domain.VendorRefundRequest) error {
	return v.refund(req)
}
func (v *opsVendor) RefundRetrySafe() bool                         { return v.retrySafe }
func (v *opsVendor) VerifyWebhook(map[string]string, []byte) error { return nil }
func (v *opsVendor) ParseWebhook([]byte) (domain.VendorWebhookEvent, error) {
	return domain.VendorWebhookEvent{}, nil
}

type opsFixture struct {
	pool     *pgxpool.Pool
	repo     *postgres.PaymentRepository
	reg      *vendor.Registry
	merchant string
}

func newOps(t *testing.T, v *opsVendor) *opsFixture {
	t.Helper()
	pool := ledgerPool(t)
	id := uuid.NewString()[:8]
	v.code = "IT" + strings.ToUpper(id)
	mustExec(t, pool, `INSERT INTO vendors (code) VALUES ($1)`, v.code)
	f := &opsFixture{pool: pool, repo: postgres.NewPaymentRepository(pool, pool), reg: vendor.NewRegistry(nil), merchant: "itest-" + id}
	mustExec(t, pool, `INSERT INTO merchants.accounts (id, name, api_key, hmac_secret_enc, status) VALUES ($1,$1,$1,'\x00','ACTIVE')`, f.merchant)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM transaction.refunds WHERE merchant_id=$1`, f.merchant)
		_, _ = pool.Exec(context.Background(), `DELETE FROM transaction.inbound WHERE merchant_id=$1`, f.merchant)
	})
	f.reg.Register(v, 10)
	return f
}

func (f *opsFixture) insert(t *testing.T, status, age string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	mustExec(t, f.pool, `INSERT INTO transaction.inbound
		(id, merchant_id, order_id, idempotency_key, vendor_code, vendor_ref_id, vendor_reference_no, payment_channel,
		 amount, fee_amount, refunded_amount, currency, status, created_at, updated_at)
		VALUES ($1,$2,$3,$3,$4,$3,'VREF-1','QRIS',1000,0,0,'IDR',$5,now()-$6::text::interval,now())`,
		id, f.merchant, id.String(), f.reg.Codes()[0], status, age)
	return id
}

func (f *opsFixture) want(t *testing.T, id uuid.UUID, status string, refunded int64) {
	t.Helper()
	var st string
	var amt int64
	if err := f.pool.QueryRow(context.Background(), `SELECT status, refunded_amount FROM transaction.inbound WHERE id=$1`, id).Scan(&st, &amt); err != nil {
		t.Fatal(err)
	}
	if st != status || amt != refunded {
		t.Fatalf("payment = %s refunded %d, want %s refunded %d", st, amt, status, refunded)
	}
}

var errTimeout = &resilience.TransientError{Err: errors.New("timeout")}

func TestRefund_RetryReusesTheNumberAndCountsOnce(t *testing.T) {
	var got []domain.VendorRefundRequest
	v := &opsVendor{retrySafe: true, refund: func(r domain.VendorRefundRequest) error {
		got = append(got, r)
		if len(got) == 1 {
			return errTimeout
		}
		return nil
	}}
	f := newOps(t, v)
	id := f.insert(t, "SUCCESS", "1 hour")
	svc := service.NewPaymentService(f.repo, f.reg, nil)
	ctx := context.Background()

	if _, err := svc.RefundPayment(ctx, f.merchant, id, 400, "x"); !errors.Is(err, domain.ErrRefundOutcomeUnknown) {
		t.Fatalf("first: %v, want ErrRefundOutcomeUnknown", err)
	}
	f.want(t, id, "SUCCESS", 0)
	if _, err := svc.RefundPayment(ctx, f.merchant, id, 300, "x"); !errors.Is(err, domain.ErrRefundUnresolved) {
		t.Fatalf("other amount while undecided: %v, want ErrRefundUnresolved", err)
	}
	tx, err := svc.RefundPayment(ctx, f.merchant, id, 400, "x")
	if err != nil || tx.RefundedAmount != 400 || tx.Status != domain.StatusPartiallyRefunded {
		t.Fatalf("retry: %+v, %v", tx, err)
	}
	f.want(t, id, "PARTIALLY_REFUNDED", 400)
	if len(got) != 2 || got[0].RefundNo != got[1].RefundNo || got[0].Resumed || !got[1].Resumed {
		t.Fatalf("vendor calls = %+v", got)
	}
	if got[0].ReferenceNo != "VREF-1" {
		t.Errorf("ReferenceNo = %q, want VREF-1", got[0].ReferenceNo)
	}
	// The next refund is a new one.
	if _, err := svc.RefundPayment(ctx, f.merchant, id, 600, "x"); err != nil {
		t.Fatal(err)
	}
	f.want(t, id, "REFUNDED", 1000)
	if got[2].RefundNo == got[1].RefundNo || got[2].Resumed || got[2].AlreadyRefunded != 400 {
		t.Errorf("new refund = %+v", got[2])
	}
}

func TestRefund_UnknownOutcomeIsNotResentToUnsafeVendor(t *testing.T) {
	calls := 0
	v := &opsVendor{refund: func(domain.VendorRefundRequest) error { calls++; return errTimeout }}
	f := newOps(t, v)
	id := f.insert(t, "SUCCESS", "1 hour")
	svc := service.NewPaymentService(f.repo, f.reg, nil)
	_, _ = svc.RefundPayment(context.Background(), f.merchant, id, 400, "x")
	if _, err := svc.RefundPayment(context.Background(), f.merchant, id, 400, "x"); !errors.Is(err, domain.ErrRefundUnresolved) {
		t.Fatalf("err = %v, want ErrRefundUnresolved", err)
	}
	mustExec(t, f.pool, `UPDATE transaction.refunds SET updated_at = now() - INTERVAL '1 hour' WHERE transaction_id=$1`, id)
	service.NewRefundService(f.repo, f.reg, zerolog.Nop()).ResumeUnknown(context.Background())
	if calls != 1 {
		t.Fatalf("vendor was asked %d times, want 1", calls)
	}
}

func TestRefund_RejectionFreesThePayment(t *testing.T) {
	reject := true
	v := &opsVendor{refund: func(domain.VendorRefundRequest) error {
		if reject {
			return domain.ErrValidation
		}
		return nil
	}}
	f := newOps(t, v)
	id := f.insert(t, "SUCCESS", "1 hour")
	svc := service.NewPaymentService(f.repo, f.reg, nil)
	if _, err := svc.RefundPayment(context.Background(), f.merchant, id, 400, "x"); !errors.Is(err, domain.ErrValidation) {
		t.Fatal(err)
	}
	reject = false
	if _, err := svc.RefundPayment(context.Background(), f.merchant, id, 1000, "x"); err != nil {
		t.Fatal(err)
	}
	f.want(t, id, "REFUNDED", 1000)
}

func TestRefund_OnlyOneRunsAtATime(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	v := &opsVendor{retrySafe: true, refund: func(domain.VendorRefundRequest) error {
		close(entered)
		<-release
		return nil
	}}
	f := newOps(t, v)
	id := f.insert(t, "SUCCESS", "1 hour")
	svc := service.NewPaymentService(f.repo, f.reg, nil)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := svc.RefundPayment(context.Background(), f.merchant, id, 1000, "x"); err != nil {
			t.Errorf("first: %v", err)
		}
	}()
	<-entered
	if _, err := svc.RefundPayment(context.Background(), f.merchant, id, 1000, "x"); !errors.Is(err, domain.ErrRefundInProgress) {
		t.Errorf("second: %v, want ErrRefundInProgress", err)
	}
	close(release)
	wg.Wait()
	f.want(t, id, "REFUNDED", 1000)
}

func TestRefund_WorkerFinishesUnknownAndCrashedRefunds(t *testing.T) {
	first := true
	v := &opsVendor{retrySafe: true, refund: func(r domain.VendorRefundRequest) error {
		if first {
			first = false
			return errTimeout
		}
		return nil
	}}
	f := newOps(t, v)
	worker := service.NewRefundService(f.repo, f.reg, zerolog.Nop())
	unknown, crashed := f.insert(t, "SUCCESS", "1 hour"), f.insert(t, "SUCCESS", "1 hour")
	_, _ = service.NewPaymentService(f.repo, f.reg, nil).RefundPayment(context.Background(), f.merchant, unknown, 1000, "x")
	if _, _, err := f.repo.BeginRefund(context.Background(), crashed, 1000, "x", true); err != nil {
		t.Fatal(err)
	}
	worker.ResumeUnknown(context.Background())
	f.want(t, unknown, "SUCCESS", 0) // too fresh: the merchant may be retrying
	age := func(d string) {
		mustExec(t, f.pool, `UPDATE transaction.refunds SET updated_at = now() - $2::text::interval WHERE merchant_id=$1`, f.merchant, d)
	}
	age("40 seconds")
	worker.ResumeUnknown(context.Background())
	f.want(t, unknown, "REFUNDED", 1000)
	f.want(t, crashed, "SUCCESS", 0) // may still be running
	age("5 minutes")
	worker.ResumeUnknown(context.Background())
	f.want(t, crashed, "REFUNDED", 1000)
}

// Refunds that only an operator can settle stay open, and must not use up the batch.
func TestRefund_WorkerIsNotBlockedByRefundsItCannotRetry(t *testing.T) {
	refuse := &opsVendor{refund: func(domain.VendorRefundRequest) error { return errTimeout }}
	manual := newOps(t, refuse)
	f := newOps(t, &opsVendor{retrySafe: true, refund: func(domain.VendorRefundRequest) error { return nil }})
	open := func(x *opsFixture, n int, age string) (id uuid.UUID) {
		for range n {
			id = x.insert(t, "SUCCESS", "1 hour")
			if _, _, err := x.repo.BeginRefund(context.Background(), id, 1000, "x", false); err != nil {
				t.Fatal(err)
			}
		}
		mustExec(t, x.pool, `UPDATE transaction.refunds SET status='UNKNOWN', updated_at = now() - $2::text::interval WHERE merchant_id=$1`, x.merchant, age)
		return id
	}
	open(manual, 100, "2 days")
	id := open(f, 1, "1 day")
	f.reg.Register(refuse, 10)
	service.NewRefundService(f.repo, f.reg, zerolog.Nop()).ResumeUnknown(context.Background())
	f.want(t, id, "REFUNDED", 1000)
}

func TestReconcile_Decisions(t *testing.T) {
	notFound, rejected := domain.ErrNotFound, domain.ErrValidation
	cases := []struct {
		name, status, age string
		answer            domain.TransactionStatus
		err               error
		want              string
	}{
		{"paid", "PENDING", "1 hour", domain.StatusSuccess, nil, "SUCCESS"},
		{"never reached the vendor", "PENDING_AMBIGUOUS", "1 hour", "", notFound, "FAILED"},
		{"known payment missing at the vendor is left alone", "PENDING", "1 hour", "", notFound, "PENDING"},
		{"lookup refused, QR may still be valid", "PENDING_AMBIGUOUS", "1 hour", "", rejected, "PENDING_AMBIGUOUS"},
		{"lookup refused, QR expired", "PENDING_AMBIGUOUS", "26 hours", "", rejected, "FAILED"},
		{"no answer at first, expired since", "PENDING_AMBIGUOUS", "1 hour", domain.StatusExpired, nil, "FAILED"},
		{"vendor down", "PENDING_AMBIGUOUS", "26 hours", "", errTimeout, "PENDING_AMBIGUOUS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := &opsVendor{status: func(domain.VendorPaymentRef) (domain.TransactionStatus, error) { return tc.answer, tc.err }}
			f := newOps(t, v)
			id := f.insert(t, tc.status, tc.age)
			service.NewReconciliationService(f.repo, f.reg, zerolog.Nop()).Reconcile(context.Background())
			f.want(t, id, tc.want, 0)
		})
	}
}

// A webhook or a refund may change the payment while the vendor is being asked.
func TestReconcile_DoesNotOverwriteANewerStatus(t *testing.T) {
	v := &opsVendor{}
	f := newOps(t, v)
	id := f.insert(t, "PENDING", "1 hour")
	v.status = func(domain.VendorPaymentRef) (domain.TransactionStatus, error) {
		mustExec(t, f.pool, `UPDATE transaction.inbound SET status='REFUNDED', refunded_amount=1000 WHERE id=$1`, id)
		return domain.StatusSuccess, nil
	}
	service.NewReconciliationService(f.repo, f.reg, zerolog.Nop()).Reconcile(context.Background())
	f.want(t, id, "REFUNDED", 1000)
}

// 300 payments at 20 ms each take 6 s one by one.
func TestReconcile_ChecksTheWholeBacklogInOneRun(t *testing.T) {
	v := &opsVendor{status: func(domain.VendorPaymentRef) (domain.TransactionStatus, error) {
		time.Sleep(20 * time.Millisecond)
		return domain.StatusSuccess, nil
	}}
	f := newOps(t, v)
	for range 300 {
		f.insert(t, "PENDING", "1 hour")
	}
	start := time.Now()
	service.NewReconciliationService(f.repo, f.reg, zerolog.Nop()).Reconcile(context.Background())
	var left int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM transaction.inbound WHERE merchant_id=$1 AND status='PENDING'`, f.merchant).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d payments left unchecked, %v", left, err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s, want well under the 6s of one by one", took)
	}
}
