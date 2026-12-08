// Turns two raw /metrics snapshots into one dashboard point: per-second rates
// from counter deltas, plus the current value of every gauge.
import { sumWhere, sumByLabel, histogramBuckets, histogramQuantile } from './prometheus.js';

const isErr5xx = (l) => l.status !== undefined && l.status.startsWith('5');
const any = () => true;

/** Counter increase between two samples, clamped at 0 (a restart resets counters). */
function delta(prev, cur, name, pred = any) {
  return Math.max(0, sumWhere(cur.samples, name, pred) - sumWhere(prev.samples, name, pred));
}

function deltaByLabel(prev, cur, name, label, pred = any) {
  const a = sumByLabel(cur.samples, name, label, pred);
  const b = sumByLabel(prev.samples, name, label, pred);
  const out = {};
  for (const k of Object.keys(a)) out[k] = Math.max(0, a[k] - (b[k] ?? 0));
  return out;
}

/**
 * @param {{t:number, samples:object[]}|null} prev previous snapshot, or null on the first poll
 * @param {{t:number, samples:object[]}} cur
 */
export function computePoint(prev, cur) {
  const s = cur.samples;
  const point = {
    t: cur.t,
    rps: null,
    errPct: null,
    p95ms: null,
    vendorCallsPs: {},
    vendorErrPct: {},
    failoverPs: {},
    dispatchPs: {},
    brokerUp: sumWhere(s, 'aggregator_broker_up') >= 1,
    brokerUpKnown: s.some((x) => x.name === 'aggregator_broker_up'),
    streamMessages: sumWhere(s, 'aggregator_broker_stream_messages'),
    streamBytes: sumWhere(s, 'aggregator_broker_stream_bytes'),
    consumers: sumWhere(s, 'aggregator_broker_stream_consumers'),
    outboxPending: sumWhere(s, 'aggregator_outbox_pending'),
    vendorHealthy: sumByLabel(s, 'aggregator_vendor_healthy', 'vendor'),
    circuit: {},
  };

  // Circuit state gauge: 0 closed, 1 half-open, 2 open.
  const circ = sumByLabel(s, 'aggregator_circuit_breaker_state', 'vendor');
  for (const v of Object.keys(circ)) point.circuit[v] = circ[v] === 2 ? 'OPEN' : circ[v] === 1 ? 'HALF_OPEN' : 'CLOSED';

  if (!prev) return point;
  const dt = cur.t - prev.t;
  if (!(dt > 0)) return null;

  const total = delta(prev, cur, 'aggregator_http_requests_total');
  const err = delta(prev, cur, 'aggregator_http_requests_total', isErr5xx);
  point.rps = total / dt;
  point.errPct = total > 0 ? (100 * err) / total : 0;

  const bCur = histogramBuckets(s, 'aggregator_http_request_duration_seconds');
  const bPrev = histogramBuckets(prev.samples, 'aggregator_http_request_duration_seconds');
  const windowed = bCur.map((b, i) => ({
    le: b.le,
    count: Math.max(0, b.count - (bPrev[i]?.count ?? 0)),
  }));
  const p95 = histogramQuantile(0.95, windowed);
  point.p95ms = Number.isNaN(p95) ? null : p95 * 1000;

  // Vendor calls: counts by vendor, then error share by vendor.
  const callsV = deltaByLabel(prev, cur, 'aggregator_vendor_call_duration_seconds_count', 'vendor');
  for (const v of Object.keys(callsV)) point.vendorCallsPs[v] = callsV[v] / dt;
  for (const v of Object.keys(callsV)) {
    const errs = delta(prev, cur, 'aggregator_vendor_call_duration_seconds_count',
      (l) => l.vendor === v && l.outcome === 'error');
    point.vendorErrPct[v] = callsV[v] > 0 ? (100 * errs) / callsV[v] : 0;
  }

  const fo = deltaByLabel(prev, cur, 'aggregator_channel_failover_total', 'channel');
  for (const c of Object.keys(fo)) point.failoverPs[c] = fo[c] / dt;

  const disp = deltaByLabel(prev, cur, 'aggregator_channel_dispatch_total', 'vendor');
  for (const v of Object.keys(disp)) point.dispatchPs[v] = disp[v] / dt;

  return point;
}
