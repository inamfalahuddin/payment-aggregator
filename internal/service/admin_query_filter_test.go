package service

import (
	"context"
	"errors"
	"testing"

	"payment-aggregator/internal/domain"
)

func TestParseDay_IsWIBStartOfDay(t *testing.T) {
	d, err := ParseDay("2026-12-07")
	if err != nil || d == nil {
		t.Fatalf("ParseDay: %v %v", d, err)
	}
	// 2026-12-07 00:00 WIB is 2026-12-06 17:00 UTC.
	if got := d.UTC().Format("2006-01-02T15:04:05"); got != "2026-12-06T17:00:00" {
		t.Fatalf("start of day = %s", got)
	}
	if none, err := ParseDay(""); err != nil || none != nil {
		t.Fatalf("empty means no bound: %v %v", none, err)
	}
	for _, bad := range []string{"07-12-2026", "2026-13-01", "yesterday"} {
		if _, err := ParseDay(bad); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("ParseDay(%q) must fail, got %v", bad, err)
		}
	}
}

func TestPaidRange_ToIsInclusive(t *testing.T) {
	from, to, err := dayRange("2026-12-01", "2026-12-07")
	if err != nil || from == nil || to == nil {
		t.Fatalf("paidRange: %v %v %v", from, to, err)
	}
	// paid_to 2026-12-07 is included, so the bound is the start of 2026-12-08 WIB.
	if got := to.UTC().Format("2006-01-02T15:04:05"); got != "2026-12-07T17:00:00" {
		t.Fatalf("exclusive end = %s", got)
	}

	if _, _, err := dayRange("2026-12-07", "2026-12-01"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("from after to must fail, got %v", err)
	}
}

func TestOutbounds_CreatedDateRangeReplacesWindow(t *testing.T) {
	store := &fakeStore{}
	svc := newQueries(store)

	// Both dates: [start of 2026-12-01 WIB, start of 2026-12-08 WIB), window ignored.
	if _, _, err := svc.Outbounds(context.Background(), OutboundQuery{Window: "1h", CreatedFrom: "2026-12-01", CreatedTo: "2026-12-07"}); err != nil {
		t.Fatal(err)
	}
	if got := store.lastOut.From.UTC().Format("2006-01-02T15:04:05"); got != "2026-11-30T17:00:00" {
		t.Fatalf("from = %s", got)
	}
	if got := store.lastOut.To.UTC().Format("2006-01-02T15:04:05"); got != "2026-12-07T17:00:00" {
		t.Fatalf("to = %s", got)
	}

	// Only a start date: the end is now.
	if _, _, err := svc.Outbounds(context.Background(), OutboundQuery{CreatedFrom: "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	if !store.lastOut.To.Equal(now) {
		t.Fatalf("open end must be now, got %v", store.lastOut.To)
	}

	// Start after end is rejected.
	if _, _, err := svc.Outbounds(context.Background(), OutboundQuery{CreatedFrom: "2026-12-07", CreatedTo: "2026-12-01"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("reversed range must fail, got %v", err)
	}
}

func TestTransactions_PaidRangeSearchAndVendorPassThrough(t *testing.T) {
	store := &fakeStore{}
	svc := newQueries(store)

	_, _, err := svc.Transactions(context.Background(), TxQuery{
		Vendor: " xendit ", Search: "  ord-42 ", PaidFrom: "2026-12-01", PaidTo: "2026-12-07", Status: "success",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := store.lastTx
	if got.Vendor != "XENDIT" || got.Search != "ord-42" || got.Status != "SUCCESS" {
		t.Fatalf("filters not normalized: %+v", got)
	}
	if got.PaidFrom == nil || got.PaidTo == nil {
		t.Fatalf("paid range not passed: %+v", got)
	}

	long := make([]byte, maxSearchLen+1)
	for i := range long {
		long[i] = 'a'
	}
	if _, _, err := svc.Transactions(context.Background(), TxQuery{Search: string(long)}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("long search must be rejected, got %v", err)
	}
}

func TestOutbounds_ValidatesStatusAndPassesVendor(t *testing.T) {
	store := &fakeStore{}
	svc := newQueries(store)

	if _, _, err := svc.Outbounds(context.Background(), OutboundQuery{Status: "NOPE"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("unknown outbound status must be rejected, got %v", err)
	}
	if _, _, err := svc.Outbounds(context.Background(), OutboundQuery{Vendor: "xendit", Status: "processing"}); err != nil {
		t.Fatal(err)
	}
	if store.lastOut.Vendor != "XENDIT" || store.lastOut.Status != "PROCESSING" {
		t.Fatalf("outbound filter: %+v", store.lastOut)
	}
}
