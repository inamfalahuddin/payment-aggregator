import http from 'k6/http';
import { check } from 'k6';
import crypto from 'k6/crypto';

export const options = {
  scenarios: {
    high_throughput_payments: {
      executor: 'constant-arrival-rate',
      rate: 50000,
      timeUnit: '1s',
      duration: '1m',
      preAllocatedVUs: 2000,
      maxVUs: 10000,
    },
  },
  thresholds: {
    http_req_duration: ['p(95)<50', 'p(99)<120'],
    http_req_failed: ['rate<0.001'],
  },
};

export default function () {
  const url = __ENV.TARGET_URL || 'http://api:8080/v1/payments';
  const payload = JSON.stringify({
    order_id: `ord_${__VU}_${__ITER}`,
    amount: 150000,
    currency: 'IDR',
    channel: 'VA_BCA',
    preferred_vendor: 'XENDIT',
  });
  const ts = Math.floor(Date.now() / 1000).toString();
  const nonce = `${__VU}-${__ITER}-${ts}`;
  const bodyHash = crypto.sha256(payload, 'hex');
  const secret = __ENV.SECRET_KEY || 'dev_secret';
  const sig = crypto.hmac('sha256', secret, `POST:/v1/payments:${ts}:${nonce}:${bodyHash}`, 'hex');

  const res = http.post(url, payload, {
    headers: {
      'Content-Type': 'application/json',
      'X-API-Key': __ENV.API_KEY || 'mrc_key_dev',
      'X-Timestamp': ts,
      'X-Nonce': nonce,
      'X-Signature': sig,
      'Idempotency-Key': `idem_${__VU}_${__ITER}`,
    },
  });

  check(res, { 'status is 200 or 202': (r) => r.status === 200 || r.status === 202 });
}
