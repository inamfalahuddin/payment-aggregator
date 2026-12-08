import { test } from 'node:test';
import assert from 'node:assert/strict';
import { computePoint } from '../dashboard/js/derive.js';
import { parseExposition } from '../dashboard/js/prometheus.js';

const snap = (t, text) => ({ t, samples: parseExposition(text) });

const BEFORE = `
aggregator_http_requests_total{status="201"} 100
aggregator_http_requests_total{status="503"} 0
aggregator_http_request_duration_seconds_bucket{le="0.1"} 90
aggregator_http_request_duration_seconds_bucket{le="0.5"} 100
aggregator_http_request_duration_seconds_bucket{le="+Inf"} 100
aggregator_vendor_call_duration_seconds_count{vendor="XENDIT",operation="create_payment",outcome="ok"} 10
aggregator_vendor_call_duration_seconds_count{vendor="XENDIT",operation="create_payment",outcome="error"} 0
aggregator_channel_failover_total{channel="QRIS",from_vendor="XENDIT"} 0
aggregator_broker_up 1
aggregator_broker_stream_messages{stream="PAYMENTS"} 1000
aggregator_outbox_pending 3
aggregator_circuit_breaker_state{vendor="XENDIT"} 2
aggregator_vendor_healthy{vendor="XENDIT"} 0
`;

const AFTER = `
aggregator_http_requests_total{status="201"} 180
aggregator_http_requests_total{status="503"} 20
aggregator_http_request_duration_seconds_bucket{le="0.1"} 150
aggregator_http_request_duration_seconds_bucket{le="0.5"} 200
aggregator_http_request_duration_seconds_bucket{le="+Inf"} 200
aggregator_vendor_call_duration_seconds_count{vendor="XENDIT",operation="create_payment",outcome="ok"} 40
aggregator_vendor_call_duration_seconds_count{vendor="XENDIT",operation="create_payment",outcome="error"} 30
aggregator_channel_failover_total{channel="QRIS",from_vendor="XENDIT"} 10
aggregator_broker_up 0
aggregator_broker_stream_messages{stream="PAYMENTS"} 1200
aggregator_outbox_pending 9
aggregator_circuit_breaker_state{vendor="XENDIT"} 2
aggregator_vendor_healthy{vendor="XENDIT"} 0
`;

const close = (a, b, eps = 1e-6) => assert.ok(Math.abs(a - b) < eps, `${a} != ${b}`);

test('first poll returns gauges but no rates', () => {
  const p = computePoint(null, snap(1000, BEFORE));
  assert.equal(p.rps, null);
  assert.equal(p.streamMessages, 1000);
  assert.equal(p.outboxPending, 3);
  assert.equal(p.circuit.XENDIT, 'OPEN');
  assert.equal(p.brokerUp, true);
});

test('rates, error share and windowed p95 come from two snapshots', () => {
  const p = computePoint(snap(1000, BEFORE), snap(1010, AFTER));
  close(p.rps, 10); // 100 requests in 10s
  close(p.errPct, 20); // 20 of 100 were 5xx
  // window buckets: le 0.1 -> 60, le 0.5 -> 100; p95 rank 95 in (0.1, 0.5]
  close(p.p95ms, (0.1 + (0.4 * (95 - 60)) / 40) * 1000);
  assert.equal(p.brokerUp, false);
});

test('vendor call rate, error share and channel failover rate', () => {
  const p = computePoint(snap(1000, BEFORE), snap(1010, AFTER));
  close(p.vendorCallsPs.XENDIT, 6); // 60 calls in 10s
  close(p.vendorErrPct.XENDIT, 50); // 30 of 60
  close(p.failoverPs.QRIS, 1);
});

test('a counter reset is treated as zero, not a negative rate', () => {
  const p = computePoint(snap(1000, AFTER), snap(1010, BEFORE));
  assert.equal(p.rps, 0);
  assert.equal(p.errPct, 0);
});

test('non-advancing timestamps yield no point', () => {
  assert.equal(computePoint(snap(1000, BEFORE), snap(1000, AFTER)), null);
});
