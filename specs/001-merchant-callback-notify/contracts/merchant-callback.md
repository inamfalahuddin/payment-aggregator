# Contract: Callback sent to the merchant

Outgoing HTTP request from the aggregator to `callback_url`. Same contract for automatic and manual (Notify) delivery.

## Request

```http
POST {callback_url}
Content-Type: application/json
User-Agent: payment-aggregator-callback/1
X-Callback-Id: 0193b7c2-6f3e-7a10-9c1d-2f4e8a1b0c55
X-Callback-Timestamp: 1765350000
X-Callback-Signature: 5f2c…(64 hex chars)
```

`X-Callback-Signature = hex(HMAC_SHA256(webhook_secret, X-Callback-Timestamp + "." + raw_body))`

### Body — inbound (payment)

```json
{
  "callback_id": "0193b7c2-6f3e-7a10-9c1d-2f4e8a1b0c55",
  "type": "PAYMENT",
  "trigger": "AUTO",
  "event_time": "2026-12-10T08:15:30Z",
  "data": {
    "transaction_id": "0193b7a0-...",
    "order_id": "ORD-1001",
    "status": "SUCCESS",
    "amount": 150000,
    "fee_amount": 1050,
    "refunded_amount": 0,
    "currency": "IDR",
    "channel": "QRIS",
    "payment_method": "QRIS",
    "paid_at": "2026-12-10T08:15:28Z"
  }
}
```

### Body — outbound (settlement / disbursement)

```json
{
  "callback_id": "…",
  "type": "SETTLEMENT",            
  "trigger": "MANUAL",
  "event_time": "2026-12-10T09:00:00Z",
  "data": {
    "transaction_id": "…",
    "period_date": "2026-12-09",
    "status": "SUCCESS",
    "gross_amount": 5000000,
    "fee_amount": 35000,
    "net_amount": 4965000,
    "currency": "IDR",
    "destination_bank_code": "BNI"
  }
}
```

`type` is `PAYMENT`, `SETTLEMENT` or `DISBURSE`. The destination account number is never sent.

## Rules

- `data.status` is the status this notification reports (the event); amounts are current at send time.
- Same `callback_id` on every retry of one notification → merchants de-duplicate on it.
- Merchant must answer **2xx within 10 s**. Anything else (non-2xx, 3xx, timeout, connection error) is a failure.
- Redirects are not followed.
- Automatic retries after failure: +1 min, +10 min, +1 h, +6 h, +18 h (6 attempts total).
- Merchants should reject requests whose timestamp is more than 5 minutes old.
