package observability

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type Metrics struct {
	HTTPRequestsTotal   *prometheus.CounterVec
	HTTPRequestDuration *prometheus.HistogramVec
	VendorCallDuration  *prometheus.HistogramVec
	CircuitBreakerState *prometheus.GaugeVec

	// Channel routing: outcome per vendor attempt (ok, error, skipped) and
	// failovers from one vendor to the next.
	ChannelDispatchTotal *prometheus.CounterVec
	ChannelFailoverTotal *prometheus.CounterVec
	VendorHealthy        *prometheus.GaugeVec

	// Broker (NATS JetStream) and outbox relay backlog, sampled periodically.
	BrokerUp              prometheus.Gauge
	BrokerStreamMessages  *prometheus.GaugeVec
	BrokerStreamBytes     *prometheus.GaugeVec
	BrokerStreamConsumers *prometheus.GaugeVec
	OutboxPending         prometheus.Gauge
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	if reg == nil {
		reg = prometheus.DefaultRegisterer
	}
	factory := promauto.With(reg)
	return &Metrics{
		HTTPRequestsTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "aggregator_http_requests_total",
			Help: "Total HTTP requests processed by status and error category",
		}, []string{"method", "path", "status", "error_category"}),
		HTTPRequestDuration: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "aggregator_http_request_duration_seconds",
			Help:    "HTTP request latency distribution in seconds",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5},
		}, []string{"method", "path"}),
		VendorCallDuration: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "aggregator_vendor_call_duration_seconds",
			Help:    "Outbound vendor HTTP call duration in seconds",
			Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
		}, []string{"vendor", "operation", "outcome"}),
		CircuitBreakerState: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "aggregator_circuit_breaker_state",
			Help: "Circuit breaker state per vendor (0=Closed, 1=HalfOpen, 2=Open)",
		}, []string{"vendor"}),
		ChannelDispatchTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "aggregator_channel_dispatch_total",
			Help: "Vendor attempts made by channel routing, by outcome (ok, error, skipped)",
		}, []string{"channel", "vendor", "outcome"}),
		ChannelFailoverTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "aggregator_channel_failover_total",
			Help: "Times a channel switched away from a vendor to the next one by priority",
		}, []string{"channel", "from_vendor"}),
		VendorHealthy: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "aggregator_vendor_healthy",
			Help: "Channel routing health per vendor (1=healthy, 0=skipped)",
		}, []string{"vendor"}),
		BrokerUp: factory.NewGauge(prometheus.GaugeOpts{
			Name: "aggregator_broker_up",
			Help: "1 when the API is connected to the NATS broker, 0 otherwise",
		}),
		BrokerStreamMessages: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "aggregator_broker_stream_messages",
			Help: "Messages stored in a JetStream stream",
		}, []string{"stream"}),
		BrokerStreamBytes: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "aggregator_broker_stream_bytes",
			Help: "Bytes stored in a JetStream stream",
		}, []string{"stream"}),
		BrokerStreamConsumers: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "aggregator_broker_stream_consumers",
			Help: "Consumers attached to a JetStream stream",
		}, []string{"stream"}),
		OutboxPending: factory.NewGauge(prometheus.GaugeOpts{
			Name: "aggregator_outbox_pending",
			Help: "Outbox events waiting to be relayed to the broker",
		}),
	}
}
