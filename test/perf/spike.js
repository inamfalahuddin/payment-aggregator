// Load for perf_check.sh. Mix: 40% create payment, 40% list payments, 20% healthz.
// PHASE: warmup | spike | soak | burst
import http from 'k6/http';
import crypto from 'k6/crypto';
import { check } from 'k6';

const BASE = __ENV.BASE_URL || 'http://api:8080';
const PEAK = Number(__ENV.PEAK_VUS || 150);
const RUN = __ENV.RUN_ID || 'run';
const PHASE = __ENV.PHASE || 'spike';

const phases = {
  // Fills connection pools and caches at peak load, so the baseline is not a cold process.
  warmup: [
    { duration: '3s', target: PEAK },
    { duration: '7s', target: PEAK },
  ],
  spike: [
    { duration: '10s', target: 20 },
    { duration: '5s', target: PEAK },
    { duration: '25s', target: PEAK },
    { duration: '5s', target: 20 },
    { duration: '10s', target: 20 },
  ],
  // Second load cycle: a leak grows again here, a filled buffer or pool does not.
  burst: [
    { duration: '3s', target: PEAK },
    { duration: '12s', target: PEAK },
  ],
  soak: [
    { duration: '10s', target: 20 },
    { duration: `${__ENV.SOAK_MINUTES || 10}m`, target: 20 },
  ],
};

export const options = {
  stages: phases[PHASE],
  // k6 leaves p(99) out of the summary unless it is asked for.
  summaryTrendStats: ['med', 'p(95)', 'p(99)', 'max'],
};

function signed(method, path, body) {
  const id = `${RUN}-${PHASE}-${__VU}-${__ITER}`;
  const ts = Math.floor(Date.now() / 1000).toString();
  const hash = crypto.sha256(body, 'hex');
  return {
    headers: {
      'Content-Type': 'application/json',
      'X-API-Key': __ENV.API_KEY,
      'X-Timestamp': ts,
      'X-Nonce': id,
      'X-Signature': crypto.hmac('sha256', __ENV.HMAC_SECRET, `${method}:${path}:${ts}:${id}:${hash}`, 'hex'),
      'Idempotency-Key': id,
    },
  };
}

export default function () {
  const pick = __ITER % 5;
  let res;
  if (pick < 2) {
    const body = JSON.stringify({
      order_id: `${RUN}-${PHASE}-${__VU}-${__ITER}`, amount: 15000, currency: 'IDR', channel: 'QRIS',
    });
    res = http.post(`${BASE}/v1/payments`, body, signed('POST', '/v1/payments', body));
  } else if (pick < 4) {
    res = http.get(`${BASE}/v1/payments`, signed('GET', '/v1/payments', ''));
  } else {
    res = http.get(`${BASE}/healthz`);
  }
  check(res, { 'status 2xx': (r) => r.status >= 200 && r.status < 300 });
}

export function handleSummary(data) {
  const v = (m) => (data.metrics[m] ? data.metrics[m].values : {});
  const d = v('http_req_duration');
  return {
    [`/out/k6_${PHASE}.json`]: JSON.stringify({
      reqs: v('http_reqs').count, rps: v('http_reqs').rate, fail_rate: v('http_req_failed').rate,
      p50_ms: d.med, p95_ms: d['p(95)'], p99_ms: d['p(99)'], max_ms: d.max,
    }),
  };
}
