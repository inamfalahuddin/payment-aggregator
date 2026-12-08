package nats

import (
	"context"
	"errors"
	"testing"

	"payment-aggregator/internal/observability"

	natsgo "github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

type fakeConn struct{ up bool }

func (f fakeConn) IsConnected() bool { return f.up }

type fakeJS struct {
	infos map[string]*natsgo.StreamInfo
}

func (f fakeJS) StreamInfo(stream string, _ ...natsgo.JSOpt) (*natsgo.StreamInfo, error) {
	info, ok := f.infos[stream]
	if !ok {
		return nil, errors.New("stream not found")
	}
	return info, nil
}

type fakeOutbox struct {
	n   int64
	err error
}

func (f fakeOutbox) CountPending(context.Context) (int64, error) { return f.n, f.err }

func gaugeValue(t *testing.T, reg *prometheus.Registry, name string, labels map[string]string) float64 {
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
			if matches(m, labels) {
				return m.GetGauge().GetValue()
			}
		}
	}
	t.Fatalf("metric %s %v not found", name, labels)
	return 0
}

func matches(m *dto.Metric, labels map[string]string) bool {
	got := map[string]string{}
	for _, lp := range m.GetLabel() {
		got[lp.GetName()] = lp.GetValue()
	}
	for k, v := range labels {
		if got[k] != v {
			return false
		}
	}
	return true
}

func TestSampler_CopiesBrokerAndOutboxState(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics := observability.NewMetrics(reg)
	js := fakeJS{infos: map[string]*natsgo.StreamInfo{
		"PAYMENTS": {State: natsgo.StreamState{Msgs: 42, Bytes: 4096, Consumers: 2}},
	}}
	s := NewSampler(fakeConn{up: true}, js, []string{"PAYMENTS"}, fakeOutbox{n: 7}, metrics)
	s.Sample(context.Background())

	if v := gaugeValue(t, reg, "aggregator_broker_up", nil); v != 1 {
		t.Fatalf("broker_up = %v, want 1", v)
	}
	checks := map[string]float64{
		"aggregator_broker_stream_messages":  42,
		"aggregator_broker_stream_bytes":     4096,
		"aggregator_broker_stream_consumers": 2,
	}
	for name, want := range checks {
		if got := gaugeValue(t, reg, name, map[string]string{"stream": "PAYMENTS"}); got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	if v := gaugeValue(t, reg, "aggregator_outbox_pending", nil); v != 7 {
		t.Fatalf("outbox_pending = %v, want 7", v)
	}
}

func TestSampler_DisconnectedAndMissingStreamReadAsZero(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics := observability.NewMetrics(reg)
	s := NewSampler(fakeConn{up: false}, fakeJS{infos: map[string]*natsgo.StreamInfo{}}, []string{"PAYMENTS"}, fakeOutbox{err: errors.New("db")}, metrics)
	s.Sample(context.Background())

	if v := gaugeValue(t, reg, "aggregator_broker_up", nil); v != 0 {
		t.Fatalf("broker_up = %v, want 0 when disconnected", v)
	}
	if v := gaugeValue(t, reg, "aggregator_broker_stream_messages", map[string]string{"stream": "PAYMENTS"}); v != 0 {
		t.Fatalf("missing stream must report 0 messages, got %v", v)
	}
}

func TestSampler_NilDependenciesDoNotPanic(t *testing.T) {
	NewSampler(nil, nil, nil, nil, nil).Sample(context.Background())
	NewSampler(fakeConn{up: true}, nil, nil, nil, observability.NewMetrics(prometheus.NewRegistry())).Sample(context.Background())
}
