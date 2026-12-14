# Data Model: Merchant Callback URL & Manual Notify

Migration: `migrations/000013_merchant_callbacks.{up,down}.sql`. Decisions: [research.md](research.md).

## 1. `transaction.inbound` (changed)

| Column | Type | Rule |
|--------|------|------|
| `callback_url` | `TEXT NULL` | New. Set from request (validated) or by trigger from `merchants.accounts.webhook_url`. Never changed after insert by application code. |

## 2. `transaction.outbound` (changed)

| Column | Type | Rule |
|--------|------|------|
| `callback_url` | `TEXT NULL` | New. Always filled by trigger from the merchant default at insert. |

### Trigger `transaction.fill_callback_url()` — `BEFORE INSERT` on both tables
`NEW.callback_url := COALESCE(NULLIF(NEW.callback_url, ''), (SELECT NULLIF(webhook_url, '') FROM merchants.accounts WHERE id = NEW.merchant_id))`

### Back-fill (in migration, before enqueue trigger exists)
`UPDATE <table> t SET callback_url = a.webhook_url FROM merchants.accounts a WHERE a.id = t.merchant_id AND t.callback_url IS NULL AND a.webhook_url <> ''`

## 3. `transaction.merchant_callbacks` (new) — one row per notification (event)

| Column | Type | Rule |
|--------|------|------|
| `id` | `UUID PK` | Sent to merchant as `X-Callback-Id` / `callback_id`; stable across retries. Trigger uses `gen_random_uuid()`. |
| `direction` | `VARCHAR(8) NOT NULL` | `INBOUND` \| `OUTBOUND` |
| `transaction_id` | `UUID NOT NULL` | `inbound.id` or `outbound.id` (no FK: inbound PK is composite/partitioned) |
| `transaction_created_at` | `TIMESTAMPTZ NULL` | Inbound only, to hit the right partition on lookup |
| `merchant_id` | `VARCHAR(32) NOT NULL` | |
| `event_key` | `VARCHAR(64) NOT NULL` | `status`, or `PARTIALLY_REFUNDED:<refunded_amount>`; `MANUAL:<uuid>` for manual jobs |
| `status_at_event` | `VARCHAR(24) NOT NULL` | Transaction status this notification reports |
| `callback_url` | `TEXT NOT NULL` | Copied from the transaction when the job is created |
| `trigger` | `VARCHAR(8) NOT NULL` | `AUTO` \| `MANUAL` |
| `actor` | `TEXT NULL` | Manual only: `role=..;ip=..;req=..` |
| `state` | `VARCHAR(12) NOT NULL` | `PENDING` \| `SENDING` \| `SENT` \| `FAILED` \| `SUPERSEDED` |
| `attempt_count` | `SMALLINT NOT NULL DEFAULT 0` | |
| `max_attempts` | `SMALLINT NOT NULL` | 6 for AUTO, 1 for MANUAL |
| `next_attempt_at` | `TIMESTAMPTZ NOT NULL DEFAULT NOW()` | |
| `locked_until` | `TIMESTAMPTZ NULL` | Lease while `SENDING` |
| `last_http_status` | `INT NULL` | |
| `last_error` | `TEXT NULL` | Short reason |
| `created_at`, `updated_at` | `TIMESTAMPTZ NOT NULL DEFAULT NOW()` | |

Constraints & indexes:
- `UNIQUE (direction, transaction_id, event_key)` — dedup of automatic events.
- `UNIQUE (direction, transaction_id) WHERE state = 'SENDING'` — one send at a time per transaction (FR-010).
- `INDEX (next_attempt_at) WHERE state = 'PENDING'` — worker claim.
- `INDEX (direction, transaction_id, created_at DESC)` — history + latest-result lateral join.
- `CHECK` on `direction`, `trigger`, `state`.

### State transitions

```text
            claim (worker)            2xx
PENDING ───────────────▶ SENDING ─────────────▶ SENT
   ▲                        │ non-2xx / error / timeout
   │  attempt_count < max   │
   └────────────────────────┤
                            │ attempt_count = max
                            ▼
                          FAILED
PENDING ──(manual Notify for same transaction + event_key succeeded)──▶ SUPERSEDED
SENDING with locked_until < now (process crash) ──worker sweep──▶ AUTO: PENDING (or FAILED if attempts used up)
                                                              MANUAL: FAILED, last_error = LEASE_EXPIRED
MANUAL jobs are inserted directly in SENDING, end in SENT or FAILED (max_attempts = 1).
```

### Trigger `transaction.enqueue_merchant_callback()` — `AFTER INSERT OR UPDATE OF status, refunded_amount`

Fires a job insert (`ON CONFLICT DO NOTHING`) when **all** hold:
- `NEW.callback_url` is not NULL/empty;
- inbound: `NEW.status IN ('SUCCESS','FAILED','EXPIRED','CANCELLED','PARTIALLY_REFUNDED','REFUNDED')`; outbound: `NEW.status IN ('SUCCESS','FAILED')`;
- INSERT, or `NEW.status IS DISTINCT FROM OLD.status`, or (inbound, `PARTIALLY_REFUNDED`, `NEW.refunded_amount > OLD.refunded_amount`).

Note: inbound rows created as `FAILED` (vendor rejection) are notified too — merchant already got the error synchronously; the callback is harmless and keeps the contract uniform. 

## 4. `transaction.merchant_callback_attempts` (new) — one row per HTTP try

| Column | Type | Rule |
|--------|------|------|
| `id` | `BIGSERIAL PK` | |
| `callback_id` | `UUID NOT NULL REFERENCES transaction.merchant_callbacks(id) ON DELETE CASCADE` | |
| `attempt_no` | `SMALLINT NOT NULL` | 1-based |
| `url` | `TEXT NOT NULL` | |
| `request_body` | `TEXT NOT NULL` | Body sent (no secrets in it) |
| `http_status` | `INT NULL` | NULL when no response |
| `response_body` | `TEXT NULL` | Truncated to 2048 bytes |
| `error` | `TEXT NULL` | `TIMEOUT`, `REDIRECT_NOT_FOLLOWED`, `BLOCKED_ADDRESS`, `NO_SIGNING_SECRET`, `HTTP_<code>`, ... |
| `duration_ms` | `INT NULL` | |
| `created_at` | `TIMESTAMPTZ NOT NULL DEFAULT NOW()` | |

Index: `(callback_id, attempt_no)`.

## 5. Go domain types (new / changed)

- `domain.Transaction.CallbackURL string` (`json:"callback_url,omitempty"`); `txSelect` and insert include it.
- `domain.TxListItem` / `domain.OutboundListItem`: `CallbackURL string`, `LastCallback *CallbackSummary` (`state`, `last_http_status`, `updated_at`).
- `domain.MerchantCallback`, `domain.CallbackAttempt` mirroring the tables; `domain.CallbackDirection`, `domain.CallbackState` constants.
- Errors: `domain.ErrNoCallbackURL` (→ 422), `domain.ErrNotifyInProgress` (→ 409).

## 6. Validation rules

| Rule | Where | Spec |
|------|-------|------|
| `callback_url` optional; if present: https (http only in development), host present, ≤ 2048 chars, not `localhost`/private IP literal | `PaymentService.CreatePayment` | FR-003, FR-005 |
| Notify refused when transaction has no `callback_url` | admin notify endpoints | FR-011 |
| Dial-time private address block; no redirects; timeout 10 s | sender | FR-005, FR-016 |
| Missing signing secret → attempt failed, not sent | sender | Edge case |
