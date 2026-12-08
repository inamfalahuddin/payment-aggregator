package nats

import (
	"context"
	"time"

	"payment-aggregator/internal/observability"

	natsgo "github.com/nats-io/nats.go"
)

// ConnChecker reports whether the NATS connection is up (implemented by *nats.Conn).
type ConnChecker interface {
	IsConnected() bool
}

// StreamInfoer reads JetStream stream state (implemented by nats.JetStreamContext).
type StreamInfoer interface {
	StreamInfo(stream string, opts ...natsgo.JSOpt) (*natsgo.StreamInfo, error)
}

// OutboxCounter counts outbox events not yet relayed to the broker.
type OutboxCounter interface {
	CountPending(ctx context.Context) (int64, error)
}

// Sampler copies broker and outbox state into Prometheus gauges. The API runs it
// on a timer, so the dashboard sees broker health without querying NATS itself.
type Sampler struct {
	conn    ConnChecker
	js      StreamInfoer
	streams []string
	outbox  OutboxCounter
	metrics *observability.Metrics
}

// NewSampler returns a sampler. js, outbox and metrics may be nil; the matching
// gauges are then left unchanged.
func NewSampler(conn ConnChecker, js StreamInfoer, streams []string, outbox OutboxCounter, metrics *observability.Metrics) *Sampler {
	return &Sampler{conn: conn, js: js, streams: streams, outbox: outbox, metrics: metrics}
}

// Sample takes one reading and updates the gauges.
func (s *Sampler) Sample(ctx context.Context) {
	if s.metrics == nil {
		return
	}
	if s.conn != nil {
		if s.conn.IsConnected() {
			s.metrics.BrokerUp.Set(1)
		} else {
			s.metrics.BrokerUp.Set(0)
		}
	}
	if s.js != nil {
		for _, stream := range s.streams {
			info, err := s.js.StreamInfo(stream)
			if err != nil {
				// A missing or unreachable stream reads as zero messages, which
				// the dashboard shows next to BrokerUp.
				s.metrics.BrokerStreamMessages.WithLabelValues(stream).Set(0)
				s.metrics.BrokerStreamBytes.WithLabelValues(stream).Set(0)
				s.metrics.BrokerStreamConsumers.WithLabelValues(stream).Set(0)
				continue
			}
			s.metrics.BrokerStreamMessages.WithLabelValues(stream).Set(float64(info.State.Msgs))
			s.metrics.BrokerStreamBytes.WithLabelValues(stream).Set(float64(info.State.Bytes))
			s.metrics.BrokerStreamConsumers.WithLabelValues(stream).Set(float64(info.State.Consumers))
		}
	}
	if s.outbox != nil {
		if n, err := s.outbox.CountPending(ctx); err == nil {
			s.metrics.OutboxPending.Set(float64(n))
		}
	}
}

// Run samples every interval until ctx is done.
func (s *Sampler) Run(ctx context.Context, interval time.Duration) {
	s.Sample(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sample(ctx)
		}
	}
}
