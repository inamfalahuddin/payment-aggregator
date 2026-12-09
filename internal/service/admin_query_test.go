package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
)

var now = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func TestParseWindow(t *testing.T) {
	from, to, err := ParseWindow("", now)
	if err != nil || !to.Equal(now) || !from.Equal(now.Add(-24*time.Hour)) {
		t.Fatalf("default must be the last 24h: from=%v to=%v err=%v", from, to, err)
	}
	from, _, err = ParseWindow("7d", now)
	if err != nil || !from.Equal(now.Add(-7*24*time.Hour)) {
		t.Fatalf("7d: from=%v err=%v", from, err)
	}
	if _, _, err := ParseWindow("2h", now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("unknown window must be a validation error, got %v", err)
	}
}

func TestParseLimit(t *testing.T) {
	cases := map[string]int{"": 50, "10": 10, "9999": 200}
	for raw, want := range cases {
		got, err := ParseLimit(raw)
		if err != nil || got != want {
			t.Errorf("ParseLimit(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"0", "-3", "abc"} {
		if _, err := ParseLimit(raw); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("ParseLimit(%q) must fail, got %v", raw, err)
		}
	}
}

func TestTxCursorRoundTrip(t *testing.T) {
	ts := time.Date(2026, 12, 5, 11, 30, 0, 123, time.UTC)
	raw := FormatTxCursor(ts, "0190-abc")
	gotT, gotID, err := ParseTxCursor(raw)
	if err != nil || !gotT.Equal(ts) || gotID != "0190-abc" {
		t.Fatalf("round trip failed: %v %q %v", gotT, gotID, err)
	}
	if tt, id, err := ParseTxCursor(""); err != nil || tt != nil || id != "" {
		t.Fatalf("empty cursor means first page: %v %q %v", tt, id, err)
	}
	if _, _, err := ParseTxCursor("nope"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("bad cursor must fail, got %v", err)
	}
}

type fakeStore struct {
	summaries []domain.ChannelSummary
	txs       []domain.TxListItem
	outs      []domain.OutboundListItem
	logs      []domain.ExchangeListItem
	lastTx    domain.TxFilter
	lastOut   domain.OutboundFilter
	lastLog   domain.ExchangeFilter
}

func (f *fakeStore) ChannelSummaries(context.Context, time.Time, time.Time) ([]domain.ChannelSummary, error) {
	return f.summaries, nil
}
func (f *fakeStore) ListTransactions(_ context.Context, q domain.TxFilter) ([]domain.TxListItem, error) {
	f.lastTx = q
	return f.txs, nil
}
func (f *fakeStore) ListOutbounds(_ context.Context, q domain.OutboundFilter) ([]domain.OutboundListItem, error) {
	f.lastOut = q
	return f.outs, nil
}
func (f *fakeStore) ListExchanges(_ context.Context, q domain.ExchangeFilter) ([]domain.ExchangeListItem, error) {
	f.lastLog = q
	return f.logs, nil
}
func (f *fakeStore) GetExchange(_ context.Context, id int64) (domain.ExchangeDetail, error) {
	if id != 7 {
		return domain.ExchangeDetail{}, domain.ErrNotFound
	}
	return domain.ExchangeDetail{ExchangeListItem: domain.ExchangeListItem{ID: 7}}, nil
}

func newQueries(store AdminQueryStore) *AdminQueries {
	return &AdminQueries{store: store, now: func() time.Time { return now }}
}

func TestSummary_TotalsAndRates(t *testing.T) {
	store := &fakeStore{summaries: []domain.ChannelSummary{
		{Channel: "VA_BCA", Total: 10, Success: 8, Pending: 1, Failed: 1, GMVSuccess: 800000, FeeSuccess: 32000},
		{Channel: "QRIS", Total: 5, Success: 5, GMVSuccess: 50000, FeeSuccess: 350},
	}}
	res, err := newQueries(store).Summary(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Window != "24h" || res.Totals.Total != 15 || res.Totals.Success != 13 {
		t.Fatalf("totals wrong: %+v", res.Totals)
	}
	if res.Totals.GMVSuccess != 850000 || res.Totals.FeeSuccess != 32350 {
		t.Fatalf("money totals wrong: %+v", res.Totals)
	}
	if got := res.Totals.SuccessRatePct; got < 86.6 || got > 86.7 {
		t.Fatalf("total success rate = %v, want about 86.67", got)
	}
	if res.Channels[1].SuccessRatePct != 100 {
		t.Fatalf("QRIS rate must be 100, got %v", res.Channels[1].SuccessRatePct)
	}
}

func TestSummary_NoTransactionsGivesZeroRate(t *testing.T) {
	res, err := newQueries(&fakeStore{}).Summary(context.Background(), "1h")
	if err != nil {
		t.Fatal(err)
	}
	if res.Totals.SuccessRatePct != 0 || len(res.Channels) != 0 {
		t.Fatalf("empty window: %+v", res)
	}
}

func TestTransactions_ValidatesStatusAndPagesWithCursor(t *testing.T) {
	ts := time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC)
	store := &fakeStore{txs: []domain.TxListItem{
		{ID: "a", CreatedAt: ts}, {ID: "b", CreatedAt: ts.Add(-time.Minute)},
	}}
	svc := newQueries(store)

	if _, _, err := svc.Transactions(context.Background(), TxQuery{Status: "BOGUS"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("unknown status must be rejected, got %v", err)
	}

	items, next, err := svc.Transactions(context.Background(), TxQuery{Channel: " qris ", Status: "success", Limit: "2"})
	if err != nil || len(items) != 2 {
		t.Fatalf("list: %v %d", err, len(items))
	}
	if store.lastTx.Channel != "QRIS" || store.lastTx.Status != "SUCCESS" || store.lastTx.Limit != 2 {
		t.Fatalf("filter not normalized: %+v", store.lastTx)
	}
	if next == "" {
		t.Fatal("a full page must return a next cursor")
	}

	// The next request carries the cursor back to the store.
	if _, _, err := svc.Transactions(context.Background(), TxQuery{Limit: "2", Cursor: next}); err != nil {
		t.Fatal(err)
	}
	if store.lastTx.BeforeTime == nil || store.lastTx.BeforeID != "b" {
		t.Fatalf("cursor not passed to store: %+v", store.lastTx)
	}

	store.txs = []domain.TxListItem{{ID: "only", CreatedAt: ts}}
	_, next, _ = svc.Transactions(context.Background(), TxQuery{Limit: "2"})
	if next != "" {
		t.Fatalf("a short page is the last page, got cursor %q", next)
	}
}

func TestExchanges_ValidatesMinStatusAndBefore(t *testing.T) {
	store := &fakeStore{logs: []domain.ExchangeListItem{{ID: 9}, {ID: 8}}}
	svc := newQueries(store)

	for _, q := range []ExchangeQuery{{MinStatus: "700"}, {MinStatus: "x"}, {Before: "0"}, {Before: "abc"}} {
		if _, _, err := svc.Exchanges(context.Background(), q); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("%+v must be rejected, got %v", q, err)
		}
	}

	_, next, err := svc.Exchanges(context.Background(), ExchangeQuery{MinStatus: "400", Limit: "2", Before: "20"})
	if err != nil {
		t.Fatal(err)
	}
	if store.lastLog.MinStatus != 400 || store.lastLog.BeforeID != 20 {
		t.Fatalf("filter not passed: %+v", store.lastLog)
	}
	if next != 8 {
		t.Fatalf("next before should be the last id, got %d", next)
	}
}

func TestExchange_RejectsBadIDAndReturnsNotFound(t *testing.T) {
	svc := newQueries(&fakeStore{})
	if _, err := svc.Exchange(context.Background(), "x"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("bad id must be validation error, got %v", err)
	}
	if _, err := svc.Exchange(context.Background(), "9"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing id must be not found, got %v", err)
	}
	if d, err := svc.Exchange(context.Background(), "7"); err != nil || d.ID != 7 {
		t.Fatalf("found: %+v %v", d, err)
	}
}
