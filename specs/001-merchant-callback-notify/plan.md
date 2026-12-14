# Implementation Plan: Merchant Callback URL & Manual Notify

**Branch**: `001-merchant-callback-notify` | **Date**: 2026-12-10 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/001-merchant-callback-notify/spec.md`

## Summary

Add a `callback_url` column to `transaction.inbound` and `transaction.outbound` (snapshot of the merchant-supplied URL or the merchant's default `webhook_url`), build merchant callback delivery, which does not exist today, and give operators a **Notify** button on both dashboard tabs.

Approach:
- **DB triggers.** A trigger fills the default `callback_url` on insert. Another trigger queues a notification job whenever a status changes. Doing this in the database covers every writer, including cancel/refund (which write no outbox event) and the future settlement job.
- **Worker.** A dispatcher sends queued jobs, signs each one with HMAC-SHA256, and retries 6 times over about 25 h.
- **Manual Notify.** An admin endpoint sends synchronously. A DB unique index stops concurrent sends to the same transaction.
- **Dashboard.** Shows the latest callback result and full attempt history.

## Technical Context

**Language/Version**: Go 1.23 (backend); vanilla ES modules (dashboard, no build step)

**Primary Dependencies**: Fiber v2, pgx v5, sonic, google/uuid, NATS JetStream (unchanged; not used for this feature)

**Storage**: PostgreSQL 16 — `transaction.inbound` (partitioned), `transaction.outbound`, new `transaction.merchant_callbacks`, `transaction.merchant_callback_attempts`

**Testing**: `go test -race ./internal/...` (unit), `go test -tags=integration ./test/integration/...` (DB), `node --test` in `web/` (dashboard helpers)

**Target Platform**: Linux containers (docker compose): `cmd/api`, `cmd/worker`

**Project Type**: Web service + embedded admin dashboard

**Performance Goals**: automatic callback first attempt ≤ 2 s after the status change (1 s poll); manual Notify result ≤ 15 s (10 s send timeout); dispatcher ≥ 50 callbacks/s per worker replica

**Constraints**:
- No SSRF: private IPs are blocked at dial time and redirects are not followed.
- Signing secret is decrypted only in memory.
- No extra writes on the hot `inbound` rows (the latest result is read with a lateral join).
- At most one in-flight send per transaction.

**Scale/Scope**: ~10 backend files touched/added, 1 migration, 1 dashboard page, 4 new admin routes, 1 new request field

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

`.specify/memory/constitution.md` is still the unfilled template, so there are no ratified principles to gate on. **Result: PASS (no gates defined).**

In place of a constitution, the plan follows existing repository conventions:

| Convention (observed) | How this plan complies |
|-----------------------|------------------------|
| Schema changes via numbered `migrations/0000NN_*.up/down.sql` | `000013_merchant_callbacks` with a full down migration |
| Derived DB data via triggers (`inbound_settlement_fields`) | Default URL and job queueing are triggers |
| Admin routes guarded by `RequireInternalCIDR` + `RequireRole(ADMIN)` | New routes are mounted in the same `admin` group |
| Outbound HTTP through `security.NewSSRFSafeClient` | The sender uses it, plus a no-redirect policy |
| Secrets stored AES-GCM encrypted | `webhook_secret_enc` is decrypted with `AESMasterKey` at send time |
| Integration tests behind `-tags=integration` | New DB tests are placed in `test/integration/` |

**Post-design re-check**: PASS. The design adds no new service, queue technology or dependency.

## Project Structure

### Documentation (this feature)

```text
specs/001-merchant-callback-notify/
├── spec.md
├── plan.md              # this file
├── research.md          # Phase 0
├── data-model.md        # Phase 1
├── quickstart.md        # Phase 1
├── contracts/
│   ├── merchant-callback.md     # request we send to merchants
│   ├── admin-api.md             # notify + history endpoints, list changes
│   ├── merchant-payment-api.md  # callback_url on POST /v1/payments
│   └── dashboard-ui.md          # Notify button, badge, history dialog
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks)
```

### Source Code (repository root)

```text
migrations/
└── 000013_merchant_callbacks.{up,down}.sql      # columns, back-fill, 2 tables, 2 triggers

internal/
├── domain/
│   ├── payment.go                 # Transaction.CallbackURL, ErrNoCallbackURL, ErrNotifyInProgress
│   ├── merchant_callback.go       # NEW: MerchantCallback, CallbackAttempt, states, payload types
│   └── admin_query.go             # TxListItem/OutboundListItem: CallbackURL, LastCallback
├── security/
│   ├── ssrf.go                    # ValidateCallbackURL (length, localhost, IP literal); no-redirect client option
│   └── callback_sign.go           # NEW: SignCallback(secret, ts, body)
├── repository/postgres/
│   ├── payment_repo.go            # insert/select callback_url
│   ├── admin_query_repo.go        # lateral join last callback; outbound callback_url
│   └── merchant_callback_repo.go  # NEW: ClaimDue, StartManual, RecordAttempt, Reschedule, Supersede, History, GetTarget
├── service/
│   ├── payment_service.go         # CreatePaymentInput.CallbackURL + validation before dispatch
│   ├── merchant_callback.go       # NEW: Sender (build body, sign, POST), Dispatcher (worker), Notifier (manual)
│   └── admin_query.go             # pass-through of new fields
├── handler/
│   ├── payment_handler.go         # callback_url in createPaymentRequest
│   ├── admin_callback_handler.go  # NEW: Notify + History (inbound/outbound)
│   └── errors.go                  # map ErrNoCallbackURL→422, ErrNotifyInProgress→409
├── router/admin_routes.go         # 4 routes
└── docs/openapi.yaml              # document field + admin routes

cmd/
├── api/main.go                    # wire Notifier (SSRF client, AES key)
└── worker/main.go                 # wire Dispatcher, 1 s ticker (replaces the discarded SSRF client)

web/dashboard/js/
├── pages/transaksi.js             # Callback column, Notify action (both tabs), history dialog
├── callback.js                    # NEW: pure helpers (badge, result text) for unit tests
└── api.js                         # (reuse adminGet/adminPost)
web/tests/callback.test.js         # NEW

test/integration/
├── merchant_callback_schema_test.go    # NEW: default fill, back-fill, enqueue rules, dedup, SENDING uniqueness
└── merchant_callback_dispatch_test.go  # NEW: claim/lease, retry schedule, supersede, httptest receiver
```

**Structure Decision**: Keep the existing single Go module layout (`cmd/`, `internal/{domain,repository,service,handler,router,security}`, `migrations/`, `test/integration/`) and the embedded dashboard under `web/dashboard`. New code goes into the existing packages; no new module or service.

## Implementation order (for /speckit-tasks)

1. Migration 000013 + schema integration tests (US1 data, FR-001/002/004/006/007).
2. `callback_url` on create payment: domain, repo, handler, validation, openapi (FR-003/005).
3. Sender + signature + URL/redirect safety (FR-013/016), unit-tested with `httptest`.
4. Repository for jobs/attempts + Dispatcher in worker (US4, FR-017/018).
5. Manual Notify endpoints + concurrency + supersede (US2, FR-009–012/019).
6. History endpoints + list `last_callback` (US3, FR-014/015).
7. Dashboard: column, Notify, history dialog (FR-008–011, 015).
8. Quickstart walkthrough.

## Risks

| Risk | Mitigation |
|------|-----------|
| Back-fill `UPDATE` on a large partitioned table locks for a long time | Batch per partition in production (quickstart note) |
| Trigger fires for rows created already `FAILED` (merchant also got a sync error) | Accepted: uniform contract, merchant de-dupes by `callback_id` |
| No operator identity in the admin API | `actor` = role + IP + request id; documented (research R8) |
| A process crash leaves a job in `SENDING`, which blocks Notify | 60 s lease in `locked_until`. Each dispatcher tick sweeps expired leases: AUTO jobs go back to `PENDING`, MANUAL jobs become `FAILED` (`LEASE_EXPIRED`). This frees the unique index within about 61 s. |

## Complexity Tracking

No constitution violations, so nothing to justify.
