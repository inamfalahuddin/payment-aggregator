# Quickstart: validating Merchant Callback URL & Manual Notify

Contracts: [merchant-callback](contracts/merchant-callback.md) · [admin-api](contracts/admin-api.md) · [merchant-payment-api](contracts/merchant-payment-api.md) · [dashboard-ui](contracts/dashboard-ui.md). Tables: [data-model.md](data-model.md).

## Prerequisites

- `make up-dev` (Postgres 16, NATS, Redis) and migrations applied through `000013`.
- API (`cmd/api`) and worker (`cmd/worker`) running, `app_env=development` (allows `http://` callback URLs and private targets for local testing).
- A test merchant in `merchants.accounts` with `webhook_url` and `webhook_secret_enc` set (encrypt the secret with the AES master key, as in `test/e2e/payment_methods_test.go`).
- A local callback receiver, e.g. `npx http-echo-server 9099` or any server that logs requests and returns a chosen status.

## Automated checks

```bash
go test -race ./internal/...                          # unit: validation, signature, backoff, sender (httptest)
go test -v -tags=integration ./test/integration/...   # DB: triggers, back-fill, claim/lease, concurrency index
cd web && npm test                                     # dashboard helpers (callback badge / result text)
```

Expected: all pass. Integration tests to look for: `merchant_callback_schema_test.go`, `merchant_callback_dispatch_test.go`.

## Manual scenarios

| # | Do | Expect | Spec |
|---|----|--------|------|
| 1 | Create a payment with `"callback_url":"http://localhost:9099/cb"` | Row in `transaction.inbound` has that `callback_url`; response shows it | US1-1, FR-003 |
| 2 | Create a payment without `callback_url` | `callback_url` = merchant `webhook_url` | US1-2, FR-004 |
| 3 | Create with `"callback_url":"ftp://x"` (or `https://10.0.0.1/cb` with `app_env=production`) | `400 VALIDATION_ERROR`, no row, no vendor call | US1-4, FR-005 |
| 4 | Change merchant `webhook_url`, re-read payment from #2 | Old address unchanged | US1-6, FR-006 |
| 5 | Insert a `transaction.outbound` row for the merchant | `callback_url` filled from merchant default | US1-5, FR-002 |
| 6 | Move payment #1 to SUCCESS (sandbox vendor callback, or `UPDATE … SET status='SUCCESS'` in dev) | Within ~2 s receiver gets one POST; signature verifies with `HMAC(secret, ts + "." + body)`; job `state=SENT` | US4-1, FR-013, FR-017 |
| 7 | Make receiver return 500, move another payment to SUCCESS | Attempt 1 fails, job `PENDING`, `next_attempt_at` ≈ +1 min; after 6 failures `FAILED` | US4-2, FR-018 |
| 8 | Dashboard → Transaksi → Incoming, press **Notify** on #7, receiver now returns 200 | Dialog shows "Callback terkirim (HTTP 200 …)"; badge "Terkirim"; pending AUTO job `SUPERSEDED` | US2-1, FR-019 |
| 9 | Receiver returns 503, press Notify | Dialog shows "Callback gagal: HTTP_503"; can press again | US2-2 |
| 10 | Payment with empty `callback_url` | Notify disabled with tooltip; `POST …/notify` → 422 `NO_CALLBACK_URL` | US2-3, FR-011 |
| 11 | Receiver sleeps 8 s; fire two `POST /v1/admin/transactions/:id/notify` at once (curl `&`) | One 200, one 409 `NOTIFY_IN_PROGRESS`; receiver got exactly one request | US2-4, SC-005 |
| 12 | Call notify without `X-Admin-Role: ADMIN` | 403 | US2-5, FR-012 |
| 13 | Open the Callback badge | "Riwayat callback" lists every attempt (time, trigger, actor, HTTP status, body) | US3, FR-014/015 |
| 14 | Outgoing tab: Notify on an outbound row | Same behaviour via `/v1/admin/outbound/:id/notify`; body `type` = SETTLEMENT/DISBURSE, no account number | FR-009 |
| 15 | Receiver returns 302 → elsewhere | Attempt failed `REDIRECT_NOT_FOLLOWED` | FR-016 |
| 16 | Merchant without `webhook_secret_enc` | Not sent; attempt `NO_SIGNING_SECRET` | Edge case |

## Rollback

`migrate down 1` drops both new tables, both triggers/functions and both `callback_url` columns. Code must be rolled back first (it selects `callback_url`).

## Production note

If `transaction.inbound` is large, run the back-fill `UPDATE` per partition in batches before deploying the trigger, rather than inside the migration transaction.
