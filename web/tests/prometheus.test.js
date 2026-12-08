import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseExposition, sumWhere, sumByLabel, histogramBuckets, histogramQuantile } from '../dashboard/js/prometheus.js';

const TEXT = `
# HELP aggregator_http_requests_total total
# TYPE aggregator_http_requests_total counter
aggregator_http_requests_total{method="POST",path="/v1/payments",status="201",error_category="none"} 100
aggregator_http_requests_total{method="POST",path="/v1/payments",status="503",error_category="vendor"} 5
aggregator_broker_up 1
aggregator_vendor_healthy{vendor="XENDIT"} 1
weird{msg="a \\"quoted\\" value, with comma"} 2
bucket_test_bucket{le="0.1"} 2
bucket_test_bucket{le="+Inf"} 4
`;

test('parseExposition reads names, labels, values and skips comments', () => {
  const s = parseExposition(TEXT);
  assert.equal(s.length, 7);
  assert.deepEqual(s[0], {
    name: 'aggregator_http_requests_total',
    labels: { method: 'POST', path: '/v1/payments', status: '201', error_category: 'none' },
    value: 100,
  });
});

test('parseExposition handles escaped quotes and commas in label values', () => {
  const s = parseExposition(TEXT).find((x) => x.name === 'weird');
  assert.equal(s.labels.msg, 'a "quoted" value, with comma');
});

test('parseExposition reads +Inf bucket bounds', () => {
  assert.equal(parseExposition(TEXT).find((x) => x.labels.le === '+Inf').value, 4);
});

test('sumWhere and sumByLabel aggregate series', () => {
  const s = parseExposition(TEXT);
  assert.equal(sumWhere(s, 'aggregator_http_requests_total'), 105);
  assert.equal(sumWhere(s, 'aggregator_http_requests_total', (l) => l.status === '503'), 5);
  assert.deepEqual(sumByLabel(s, 'aggregator_http_requests_total', 'status'), { 201: 100, 503: 5 });
});

test('histogramBuckets sorts by le with +Inf last', () => {
  assert.deepEqual(histogramBuckets(parseExposition(TEXT), 'bucket_test'), [
    { le: 0.1, count: 2 },
    { le: Infinity, count: 4 },
  ]);
});

test('histogramQuantile interpolates inside the bucket like histogram_quantile', () => {
  const buckets = [
    { le: 0.1, count: 50 },
    { le: 0.5, count: 100 },
    { le: Infinity, count: 100 },
  ];
  assert.ok(Math.abs(histogramQuantile(0.5, buckets) - 0.1) < 1e-9);
  assert.ok(Math.abs(histogramQuantile(0.75, buckets) - 0.3) < 1e-9);
});

test('histogramQuantile returns the last finite bound when the rank lands in +Inf', () => {
  assert.equal(histogramQuantile(0.95, [{ le: 1, count: 10 }, { le: Infinity, count: 20 }]), 1);
});

test('histogramQuantile returns NaN without observations', () => {
  assert.ok(Number.isNaN(histogramQuantile(0.95, [])));
  assert.ok(Number.isNaN(histogramQuantile(0.95, [{ le: 1, count: 0 }, { le: Infinity, count: 0 }])));
});
