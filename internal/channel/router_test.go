package channel

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/observability"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

type fakeStore struct {
	channels []domain.Channel
	err      error
	loads    int
}

func (f *fakeStore) ListChannels(context.Context) ([]domain.Channel, error) {
	f.loads++
	if f.err != nil {
		return nil, f.err
	}
	return f.channels, nil
}

type fakeExec struct {
	registered map[string]bool
	def        string
	errs       map[string]error
	calls      []string
	supports   *bool
}

func (f *fakeExec) SupportsChannel(string, string) (supported, known bool) {
	if f.supports == nil {
		return false, false
	}
	return *f.supports, true
}

func (f *fakeExec) Resolve(string) string { return f.def }
func (f *fakeExec) IsRegistered(code string) bool {
	return f.registered[code]
}
func (f *fakeExec) ExecuteCreatePayment(_ context.Context, code string, _ domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	f.calls = append(f.calls, code)
	if err := f.errs[code]; err != nil {
		return domain.VendorCreateResponse{}, err
	}
	return domain.VendorCreateResponse{VendorRefID: "ref-" + code, Status: domain.StatusPending}, nil
}

func allRegistered(codes ...string) map[string]bool {
	m := make(map[string]bool, len(codes))
	for _, c := range codes {
		m[c] = true
	}
	return m
}

func qrisChannel() domain.Channel {
	return domain.Channel{Code: "QRIS", Enabled: true, Vendors: []domain.ChannelVendor{
		{VendorCode: "B", Priority: 2, Enabled: true},
		{VendorCode: "A", Priority: 1, Enabled: true},
		{VendorCode: "C", Priority: 3, Enabled: false},
	}}
}

func TestCandidates_LegacyFallbackWhenChannelUnknown(t *testing.T) {
	store := &fakeStore{}
	exec := &fakeExec{registered: allRegistered("A"), def: "A"}
	r := NewRouter(store, exec, NewHealth(3, time.Minute, nil), nil, time.Minute)
	if got := r.Candidates(context.Background(), "VA_BCA", ""); !reflect.DeepEqual(got, []string{"A"}) {
		t.Fatalf("unknown channel must use the default vendor, got %v", got)
	}
}

func TestCandidates_OrderedByPriorityAndSkipsDisabledVendors(t *testing.T) {
	store := &fakeStore{channels: []domain.Channel{qrisChannel()}}
	exec := &fakeExec{registered: allRegistered("A", "B", "C"), def: "A"}
	r := NewRouter(store, exec, NewHealth(3, time.Minute, nil), nil, time.Minute)
	got := r.Candidates(context.Background(), "qris", "")
	if !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Fatalf("want priority order without disabled C, got %v", got)
	}
}

func TestCandidates_PreferredVendorMovesFirst(t *testing.T) {
	store := &fakeStore{channels: []domain.Channel{qrisChannel()}}
	exec := &fakeExec{registered: allRegistered("A", "B", "C"), def: "A"}
	r := NewRouter(store, exec, NewHealth(3, time.Minute, nil), nil, time.Minute)
	if got := r.Candidates(context.Background(), "QRIS", " b "); !reflect.DeepEqual(got, []string{"B", "A"}) {
		t.Fatalf("preferred B must go first, got %v", got)
	}
	// A preference that the channel does not list is ignored.
	if got := r.Candidates(context.Background(), "QRIS", "C"); !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Fatalf("unlisted preference must be ignored, got %v", got)
	}
}

func TestCandidates_UnregisteredVendorIsDropped(t *testing.T) {
	store := &fakeStore{channels: []domain.Channel{qrisChannel()}}
	exec := &fakeExec{registered: allRegistered("B"), def: "B"}
	r := NewRouter(store, exec, NewHealth(3, time.Minute, nil), nil, time.Minute)
	if got := r.Candidates(context.Background(), "QRIS", ""); !reflect.DeepEqual(got, []string{"B"}) {
		t.Fatalf("vendor not loaded in this process must be dropped, got %v", got)
	}
}

func TestCandidates_DisabledChannelUsesLegacyFallback(t *testing.T) {
	ch := qrisChannel()
	ch.Enabled = false
	exec := &fakeExec{registered: allRegistered("A", "B"), def: "B"}
	r := NewRouter(&fakeStore{channels: []domain.Channel{ch}}, exec, NewHealth(3, time.Minute, nil), nil, time.Minute)
	if got := r.Candidates(context.Background(), "QRIS", ""); !reflect.DeepEqual(got, []string{"B"}) {
		t.Fatalf("disabled channel must fall back to the default, got %v", got)
	}
}

func TestCandidates_CachesUntilTTLOrInvalidate(t *testing.T) {
	store := &fakeStore{channels: []domain.Channel{qrisChannel()}}
	exec := &fakeExec{registered: allRegistered("A", "B"), def: "A"}
	r := NewRouter(store, exec, NewHealth(3, time.Minute, nil), nil, 5*time.Second)
	now := time.Unix(1_000, 0)
	r.now = func() time.Time { return now }

	ctx := context.Background()
	r.Candidates(ctx, "QRIS", "")
	r.Candidates(ctx, "QRIS", "")
	if store.loads != 1 {
		t.Fatalf("second lookup within TTL must use the cache, loads=%d", store.loads)
	}

	now = now.Add(6 * time.Second)
	r.Candidates(ctx, "QRIS", "")
	if store.loads != 2 {
		t.Fatalf("expired TTL must reload, loads=%d", store.loads)
	}

	r.Invalidate()
	r.Candidates(ctx, "QRIS", "")
	if store.loads != 3 {
		t.Fatalf("invalidate must force a reload, loads=%d", store.loads)
	}
}

func TestCandidates_StoreErrorKeepsLastGoodConfig(t *testing.T) {
	store := &fakeStore{channels: []domain.Channel{qrisChannel()}}
	exec := &fakeExec{registered: allRegistered("A", "B"), def: "A"}
	r := NewRouter(store, exec, NewHealth(3, time.Minute, nil), nil, time.Minute)
	ctx := context.Background()
	r.Candidates(ctx, "QRIS", "")

	store.err = errors.New("db down")
	r.Invalidate()
	if got := r.Candidates(ctx, "QRIS", ""); !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Fatalf("a failed reload must keep the last good routes, got %v", got)
	}
}

func TestDispatch_FailsOverAndRecordsMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics := observability.NewMetrics(reg)
	store := &fakeStore{channels: []domain.Channel{qrisChannel()}}
	exec := &fakeExec{
		registered: allRegistered("A", "B"),
		def:        "A",
		errs:       map[string]error{"A": fmt.Errorf("%w: open", domain.ErrVendorUnavailable)},
	}
	health := NewHealth(3, time.Minute, nil)
	r := NewRouter(store, exec, health, metrics, time.Minute)

	out, err := r.Dispatch(context.Background(), domain.VendorCreateRequest{Channel: "QRIS", Amount: 1000}, "")
	if err != nil {
		t.Fatalf("dispatch should succeed via B: %v", err)
	}
	if out.Vendor != "B" || out.Response.VendorRefID != "ref-B" {
		t.Fatalf("want B, got %+v", out)
	}
	if !reflect.DeepEqual(exec.calls, []string{"A", "B"}) {
		t.Fatalf("calls = %v", exec.calls)
	}

	checks := []struct {
		name   string
		labels map[string]string
		want   float64
	}{
		{"aggregator_channel_dispatch_total", map[string]string{"channel": "QRIS", "vendor": "A", "outcome": "error"}, 1},
		{"aggregator_channel_dispatch_total", map[string]string{"channel": "QRIS", "vendor": "B", "outcome": "ok"}, 1},
		{"aggregator_channel_failover_total", map[string]string{"channel": "QRIS", "from_vendor": "A"}, 1},
		{"aggregator_vendor_healthy", map[string]string{"vendor": "A"}, 1},
	}
	for _, c := range checks {
		if got := metricValue(t, reg, c.name, c.labels); got != c.want {
			t.Errorf("%s %v = %v, want %v", c.name, c.labels, got, c.want)
		}
	}

	// A second payment: A is still under the threshold, so it is tried again.
	if _, err := r.Dispatch(context.Background(), domain.VendorCreateRequest{Channel: "QRIS"}, ""); err != nil {
		t.Fatal(err)
	}
	if got := metricValue(t, reg, "aggregator_channel_dispatch_total", map[string]string{"channel": "QRIS", "vendor": "A", "outcome": "error"}); got != 2 {
		t.Fatalf("second error on A not counted, got %v", got)
	}
}

func TestDispatch_SkipsVendorAfterThresholdAndCountsSkip(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics := observability.NewMetrics(reg)
	store := &fakeStore{channels: []domain.Channel{qrisChannel()}}
	exec := &fakeExec{
		registered: allRegistered("A", "B"),
		def:        "A",
		errs:       map[string]error{"A": fmt.Errorf("%w: open", domain.ErrVendorUnavailable)},
	}
	health := NewHealth(1, time.Minute, nil)
	r := NewRouter(store, exec, health, metrics, time.Minute)

	if _, err := r.Dispatch(context.Background(), domain.VendorCreateRequest{Channel: "QRIS"}, ""); err != nil {
		t.Fatal(err)
	}
	exec.calls = nil
	if _, err := r.Dispatch(context.Background(), domain.VendorCreateRequest{Channel: "QRIS"}, ""); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(exec.calls, []string{"B"}) {
		t.Fatalf("A is unhealthy and must not be called, calls=%v", exec.calls)
	}
	if got := metricValue(t, reg, "aggregator_channel_dispatch_total", map[string]string{"channel": "QRIS", "vendor": "A", "outcome": "skipped"}); got != 1 {
		t.Fatalf("skipped attempt not counted, got %v", got)
	}
}

func TestDispatch_ReturnsErrorWhenEveryVendorFails(t *testing.T) {
	store := &fakeStore{channels: []domain.Channel{qrisChannel()}}
	exec := &fakeExec{
		registered: allRegistered("A", "B"),
		def:        "A",
		errs: map[string]error{
			"A": fmt.Errorf("%w: open", domain.ErrVendorUnavailable),
			"B": fmt.Errorf("%w: open", domain.ErrVendorUnavailable),
		},
	}
	r := NewRouter(store, exec, NewHealth(3, time.Minute, nil), nil, time.Minute)
	_, err := r.Dispatch(context.Background(), domain.VendorCreateRequest{Channel: "QRIS"}, "")
	if !errors.Is(err, domain.ErrVendorUnavailable) {
		t.Fatalf("want ErrVendorUnavailable, got %v", err)
	}
}

// metricValue returns the value of the one sample of name whose labels include want.
func metricValue(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
		for _, m := range fam.GetMetric() {
			if labelsMatch(m, want) {
				return sampleValue(m)
			}
		}
	}
	return 0
}

func labelsMatch(m *dto.Metric, want map[string]string) bool {
	got := map[string]string{}
	for _, lp := range m.GetLabel() {
		got[lp.GetName()] = lp.GetValue()
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

func sampleValue(m *dto.Metric) float64 {
	if m.GetCounter() != nil {
		return m.GetCounter().GetValue()
	}
	if m.GetGauge() != nil {
		return m.GetGauge().GetValue()
	}
	return 0
}

func TestDispatch_UnknownChannel(t *testing.T) {
	yes, no := true, false
	disabled := domain.Channel{Code: "VA_BCA"}
	cases := []struct {
		name     string
		channels []domain.Channel
		supports *bool // what the default vendor says; nil when it does not say
		rejected bool
	}{
		{"vendor does not support it", nil, &no, true},
		{"vendor does not support it, disabled row", []domain.Channel{disabled}, &no, true},
		{"vendor supports it", []domain.Channel{qrisChannel()}, &yes, false},
		{"vendor does not say, others are configured", []domain.Channel{qrisChannel()}, nil, true},
		{"vendor does not say, disabled row", []domain.Channel{disabled}, nil, false},
		{"vendor does not say, nothing configured", nil, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exec := &fakeExec{registered: allRegistered("A", "B"), def: "A", supports: tc.supports}
			r := NewRouter(&fakeStore{channels: tc.channels}, exec, NewHealth(3, time.Minute, nil), nil, time.Minute)
			_, err := r.Dispatch(context.Background(), domain.VendorCreateRequest{Channel: "VA_BCA"}, "")
			if tc.rejected && (!errors.Is(err, domain.ErrValidation) || len(exec.calls) != 0) {
				t.Errorf("err = %v, calls = %v; want ErrValidation and no call", err, exec.calls)
			}
			if !tc.rejected && (err != nil || len(exec.calls) != 1) {
				t.Errorf("err = %v, calls = %v; want one call", err, exec.calls)
			}
		})
	}
}
