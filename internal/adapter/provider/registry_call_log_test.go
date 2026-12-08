package vendor

import (
	"context"
	"errors"
	"sync"
	"testing"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/observability"
	"payment-aggregator/internal/resilience"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
)

// memCallLog keeps every logged call in memory.
type memCallLog struct {
	mu      sync.Mutex
	entries []domain.VendorCallLog
	vendors []string
}

func (m *memCallLog) LogVendorCall(_ context.Context, vendorCode string, l domain.VendorCallLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vendors = append(m.vendors, vendorCode)
	m.entries = append(m.entries, l)
	return nil
}

// scriptedVendor returns the scripted errors in order, then succeeds.
type scriptedVendor struct {
	fakeVendor
	errs  []error
	calls int
}

func (s *scriptedVendor) CreatePayment(context.Context, domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	s.calls++
	if s.calls <= len(s.errs) {
		return domain.VendorCreateResponse{}, s.errs[s.calls-1]
	}
	return domain.VendorCreateResponse{VendorRefID: "ref-1", Status: domain.StatusPending}, nil
}

func callLogTestRequest() domain.VendorCreateRequest {
	return domain.VendorCreateRequest{
		TransactionID: uuid.NewString(),
		OrderID:       "ord-log-1",
		Amount:        15000,
		Currency:      "IDR",
		Channel:       "QRIS",
	}
}

func TestRegistry_LogsEverySuccessfulCall(t *testing.T) {
	reg := NewRegistry(observability.NewMetrics(prometheus.NewRegistry()))
	logs := &memCallLog{}
	reg.SetCallLogger(logs)
	reg.Register(&scriptedVendor{fakeVendor: fakeVendor{code: "XENDIT"}}, 5)

	if _, err := reg.ExecuteCreatePayment(context.Background(), "XENDIT", callLogTestRequest()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(logs.entries) != 1 {
		t.Fatalf("want 1 log entry, got %d", len(logs.entries))
	}
	got := logs.entries[0]
	if logs.vendors[0] != "XENDIT" || got.Status != domain.VendorCallSuccess || got.Attempt != 1 {
		t.Fatalf("unexpected entry: vendor=%s %+v", logs.vendors[0], got)
	}
	if got.VendorRefID != "ref-1" || got.OrderID != "ord-log-1" || got.Operation != "CREATE_PAYMENT" {
		t.Fatalf("entry lacks request or response fields: %+v", got)
	}
}

func TestRegistry_LogsEachRetryAttemptThenSuccess(t *testing.T) {
	reg := NewRegistry(observability.NewMetrics(prometheus.NewRegistry()))
	logs := &memCallLog{}
	reg.SetCallLogger(logs)
	vendor := &scriptedVendor{
		fakeVendor: fakeVendor{code: "DOKU"},
		errs: []error{
			&resilience.TransientError{Err: errors.New("doku status 503"), StatusCode: 503},
			&resilience.TransientError{Err: errors.New("timeout"), StatusCode: 0},
		},
	}
	reg.Register(vendor, 5)

	if _, err := reg.ExecuteCreatePayment(context.Background(), "DOKU", callLogTestRequest()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(logs.entries) != 3 {
		t.Fatalf("want 3 attempts logged, got %d", len(logs.entries))
	}
	first, second, third := logs.entries[0], logs.entries[1], logs.entries[2]
	if first.Attempt != 1 || first.Status != domain.VendorCallFailed || !first.Retryable || first.HTTPStatus != 503 {
		t.Fatalf("attempt 1 wrong: %+v", first)
	}
	if first.VendorRefID != "" || first.ErrorMessage == "" {
		t.Fatalf("failed attempt must carry the error and no reference: %+v", first)
	}
	if second.Attempt != 2 || second.Status != domain.VendorCallFailed || !second.Retryable {
		t.Fatalf("attempt 2 wrong: %+v", second)
	}
	if third.Attempt != 3 || third.Status != domain.VendorCallSuccess || third.VendorRefID != "ref-1" {
		t.Fatalf("attempt 3 wrong: %+v", third)
	}
}

func TestRegistry_LogsRejectionWithoutRetry(t *testing.T) {
	reg := NewRegistry(observability.NewMetrics(prometheus.NewRegistry()))
	logs := &memCallLog{}
	reg.SetCallLogger(logs)
	vendor := &scriptedVendor{
		fakeVendor: fakeVendor{code: "MIDTRANS"},
		errs:       []error{errors.New("card declined")},
	}
	reg.Register(vendor, 5)

	if _, err := reg.ExecuteCreatePayment(context.Background(), "MIDTRANS", callLogTestRequest()); err == nil {
		t.Fatal("rejection must be returned to the caller")
	}
	if vendor.calls != 1 {
		t.Fatalf("a non-transient rejection must not be retried, calls=%d", vendor.calls)
	}
	if len(logs.entries) != 1 {
		t.Fatalf("want 1 log entry, got %d", len(logs.entries))
	}
	got := logs.entries[0]
	if got.Status != domain.VendorCallFailed || got.Retryable || got.ErrorMessage != "card declined" {
		t.Fatalf("rejection logged wrong: %+v", got)
	}
}

func TestRegistry_WithoutCallLoggerStillWorks(t *testing.T) {
	reg := NewRegistry(observability.NewMetrics(prometheus.NewRegistry()))
	reg.Register(fakeVendor{code: "MANJO"}, 5)
	if _, err := reg.ExecuteCreatePayment(context.Background(), "MANJO", callLogTestRequest()); err != nil {
		t.Fatalf("unexpected error without a logger: %v", err)
	}
}
