# Research: Merchant Callback URL & Manual Notify

**Feature**: [spec.md](spec.md) · **Plan**: [plan.md](plan.md) · **Date**: 2026-12-10

## Current state (from the codebase)

| Area | Finding | Source |
|------|---------|--------|
| Merchant default address | `merchants.accounts.webhook_url` + `webhook_secret_enc` (AES-256-GCM, master key `security.aes_master_key_hex`) | `migrations/000001`, `000010`, `internal/repository/postgres/payment_repo.go` |
| Merchant delivery | **Not implemented.** Worker builds `security.NewSSRFSafeClient` and discards it; outbox events only go to NATS subject `payments.events.*` with no consumer that calls merchants | `cmd/worker/main.go` |
| Status writers (inbound) | create (`CreateTransactionWithOutbox`), vendor webhook (`UpdateStatusByVendorRefWithOutbox`), reconciliation, cancel/refund (`UpdateStatusAndRefund` — **no outbox event**) | `internal/service/*.go` |
| Status writers (outbound) | **No Go code writes `transaction.outbound`** yet (settlement job pending, see `docs/superpowers/specs/2026-12-07-settlement-h1-design.md`) | grep |
| Admin auth | `RequireInternalCIDR` + `RequireRole(ADMIN)` from `X-Admin-Role` header; **no individual operator identity** | `internal/router/admin_routes.go`, `internal/middleware/rbac_abac.go` |
| Dashboard | `web/dashboard/js/pages/transaksi.js` — Incoming/Outgoing tabs, `actionCell` + `ACTIONS` map + `openDialog` for Cancel/Refund | `web/dashboard/js/*` |
| SSRF client | Blocks private IPs at dial time; **does not disable redirects**; `ValidateWebhookURL` checks scheme + host only | `internal/security/ssrf.go` |
| DB | PostgreSQL 16; `transaction.inbound` partitioned by `created_at`, PK `(id, created_at)`, already has a BEFORE trigger | `docker-compose.yml`, `migrations/000009` |

## Decisions

### R1. Where the callback address lives
- **Decision**: Add nullable `callback_url TEXT` to `transaction.inbound` and `transaction.outbound`. A `BEFORE INSERT` trigger fills it from `merchants.accounts.webhook_url` when the insert leaves it NULL/empty. Back-fill existing rows in the migration.
- **Rationale**: Matches the user's request exactly (column on both tables). Doing the default in the DB covers every writer, including the not-yet-written settlement job, so no code path can forget it. Snapshot semantics (FR-006) come for free.
- **Alternatives**: Default in Go only (misses outbound, which has no Go writer); read the merchant address at send time (breaks FR-006).

### R2. How automatic notifications are triggered
- **Decision**: An `AFTER INSERT OR UPDATE OF status, refunded_amount` row trigger on both tables inserts a job into `transaction.merchant_callbacks` when the new status is notifiable and differs from the old one (or refunded_amount grew for PARTIALLY_REFUNDED). Dedup key `(direction, transaction_id, event_key)` with `ON CONFLICT DO NOTHING`.
- **Rationale**: Cancel/refund do not write outbox events and outbound has no Go writer, so hooking the existing outbox/NATS path would miss events. The job row is written in the same DB transaction as the status change (transactional outbox, same guarantee as today). Project already uses triggers for derived data (`inbound_settlement_fields`).
- **Alternatives**: NATS JetStream consumer on `payments.events.*` (incomplete event coverage, payloads differ per event type, `WEBHOOK_DISPATCH` uses the outbox id as aggregate id); explicit Go calls in every writer (easy to miss one).

### R3. Delivery worker & retries
- **Decision**: New `service.CallbackDispatcher` in `cmd/worker`, ticked every 1 s. Claims up to 50 due jobs with `FOR UPDATE SKIP LOCKED`, marks them `SENDING` with a 60 s lease, sends, records an attempt, then `SENT`, or reschedules. Schedule after attempt n: 1 min, 10 min, 1 h, 6 h, 18 h → 6 attempts ≈ 25 h (FR-018). After the 6th failure the job becomes `FAILED`. Jobs whose lease expired are claimable again (worker crash).
- **Rationale**: Same DB-polling pattern as the outbox relay, no new infrastructure; `SKIP LOCKED` lets several worker replicas run.
- **Alternatives**: JetStream redelivery with backoff (needs a new stream + consumer, harder to show history in the dashboard).

### R4. Manual Notify
- **Decision**: Synchronous admin endpoints `POST /v1/admin/transactions/:id/notify` and `POST /v1/admin/outbound/:id/notify`. The API process inserts a `MANUAL` job already in `SENDING`, sends immediately (10 s timeout), records the attempt and returns the result. A partial unique index `(direction, transaction_id) WHERE status = 'SENDING'` makes a second concurrent press fail with `409 NOTIFY_IN_PROGRESS` (FR-010, SC-005). On 2xx, pending `AUTO` jobs for the same transaction and same `event_key` become `SUPERSEDED` (FR-019).
- **Rationale**: Operators see the result within the request (SC-003); no polling UI needed. Uniqueness enforced by the DB, not by UI state.
- **Alternatives**: Enqueue and poll (slower feedback, more UI); in-memory mutex (does not work across API replicas).

### R5. Payload & signature (merchant contract)
- **Decision**: JSON body (see [contracts/merchant-callback.md](contracts/merchant-callback.md)). Headers `X-Callback-Id` (job id, stable across retries), `X-Callback-Timestamp` (unix seconds), `X-Callback-Signature` = hex HMAC-SHA256(secret, `timestamp + "." + body`). Secret = AES-GCM-decrypt(`webhook_secret_enc`). No secret → do not send, attempt recorded as failed `NO_SIGNING_SECRET`.
- **Rationale**: Common gateway practice (Stripe/Xendit-like), reuses `security.ComputeHMACSHA256Hex`. Timestamp in the signed string lets merchants reject replays.
- **Alternatives**: Sign body only (replayable); reuse the merchant's API HMAC secret (mixes inbound-auth and outbound-auth keys).

### R6. Payload content: snapshot or current
- **Decision**: The job stores `status` (the event). Body is built at send time from the current row for amounts, with `status` from the job. Manual Notify creates a job with the **current** status.
- **Rationale**: Each event is delivered in order of meaning; retries of an old event do not claim a newer status. Manual Notify always reflects now (spec assumption).

### R7. URL validation / SSRF
- **Decision**: At create time: `security.ValidateWebhookURL` (HTTPS, HTTP only when `app_env=development`), length ≤ 2048, reject IP-literal hosts in blocked ranges, reject `localhost`. At send time: the existing SSRF-safe dialer (DNS rebinding), plus `CheckRedirect` returning `http.ErrUseLastResponse` so 3xx is recorded as failed (FR-016). Response body stored truncated to 2 KB.
- **Rationale**: DNS names can only be judged at connect time; the dialer already does that.

### R8. Operator identity for manual attempts
- **Decision**: Record `actor` as `role=<X-Admin-Role>;ip=<client IP>;req=<request id>`. A real operator name is not available — the admin API has no user identity today.
- **Rationale**: Best evidence available without building login; documented limitation. If operator accounts are added later, the column takes the user id.

### R9. Latest result on list views
- **Decision**: `LEFT JOIN LATERAL` the newest job per row (index `(direction, transaction_id, created_at DESC)`) in the admin list queries. No summary columns on the transaction tables.
- **Rationale**: Avoids extra writes on the hot partitioned table (and its settlement trigger); a page is ≤ 100 rows so the lateral join is cheap.

### R10. Back-fill
- **Decision**: Single `UPDATE ... FROM merchants.accounts` per table inside the migration, before the enqueue trigger is created (so no jobs are generated for history).
- **Rationale**: Current volumes are small (dev/sandbox). If production tables are large, run the back-fill in batches by partition — noted in quickstart.

## Open items
None. All NEEDS CLARIFICATION resolved (spec Q1 → A).
