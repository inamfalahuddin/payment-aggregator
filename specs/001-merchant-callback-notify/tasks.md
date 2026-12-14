---

description: "Task list for Merchant Callback URL & Manual Notify"
---

# Tasks: Merchant Callback URL & Manual Notify

**Input**: Design documents from `specs/001-merchant-callback-notify/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Included. The spec does not ask for TDD, but plan.md and quickstart.md name these test files, and the code moves money-related notifications. Write each test before its implementation and confirm it fails first.

**Organization**: Tasks are grouped by user story, in spec priority order: US1 (P1) → US2 (P1) → US4 (P1) → US3 (P2).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on unfinished tasks)
- **[Story]**: US1 = callback_url per transaction, US2 = manual Notify, US3 = delivery history, US4 = automatic delivery
- Paths are relative to the repository root (single Go module + embedded dashboard)

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Configuration the later phases rely on

- [ ] T001 Add callback settings to config: `callback_timeout` (default 10s), `callback_poll_interval` (default 1s), `callback_batch_size` (default 50), `callback_lease` (default 60s), with defaults and TOML keys in internal/config/config.go, plus the keys in .config.toml and .env.example
- [ ] T002 [P] Add unit tests for the new config defaults and overrides in internal/config/config_test.go

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Schema, domain types and the signed HTTP sender shared by US1–US4

**⚠️ CRITICAL**: No user story work can begin until this phase is complete

- [ ] T003 Write migration migrations/000013_merchant_callbacks.up.sql. Contents, all per data-model.md:
  - Add the `callback_url` column on both tables (data-model.md `transaction.inbound.callback_url`, `transaction.outbound.callback_url`).
  - Create the `BEFORE INSERT` trigger function `transaction.fill_callback_url()` on both tables.
  - Back-fill both tables from `merchants.accounts.webhook_url`.
  - Create table `transaction.merchant_callbacks` with every column, CHECK, unique and partial index from data-model.md §3. Cover all of its fields: `id`, `direction`, `transaction_id`, `transaction_created_at`, `merchant_id`, `event_key`, `status_at_event`, `callback_url`, `trigger`, `actor`, `state`, `attempt_count`, `max_attempts`, `next_attempt_at`, `locked_until`, `last_http_status`, `last_error`, `created_at`, `updated_at`.
  - Create table `transaction.merchant_callback_attempts` per data-model.md §4. Cover all of its fields: `id`, `callback_id`, `attempt_no`, `url`, `request_body`, `http_status`, `response_body`, `error`, `duration_ms`, `created_at`.
  - Create the `AFTER INSERT OR UPDATE OF status, refunded_amount` trigger function `transaction.enqueue_merchant_callback()` on both tables. Firing rules and `event_key` format follow data-model.md §3. AUTO jobs get `max_attempts` = 6.
  - Order inside the file: back-fill before creating the enqueue trigger (research.md R10).
- [ ] T004 Write migrations/000013_merchant_callbacks.down.sql dropping both triggers and functions, both new tables and both `callback_url` columns
- [ ] T005 [P] Create internal/domain/merchant_callback.go:
  - Types `CallbackDirection` (INBOUND/OUTBOUND), `CallbackTrigger` (AUTO/MANUAL) and `CallbackState` (PENDING/SENDING/SENT/FAILED/SUPERSEDED). Values per data-model.md `merchant_callbacks.direction`, `.trigger`, `.state`.
  - Structs `MerchantCallback` and `CallbackAttempt` mirroring data-model.md §3–4.
  - `CallbackSummary` (state, last_http_status, updated_at).
  - Payload structs for PAYMENT, SETTLEMENT and DISBURSE bodies per contracts/merchant-callback.md.
  - `CallbackRetrySchedule` = [1m, 10m, 1h, 6h, 18h] (research.md R3).
- [ ] T006 [P] Add `ErrNoCallbackURL` and `ErrNotifyInProgress` in internal/domain/payment.go. Map them in internal/handler/errors.go: `ErrNoCallbackURL` → 422 `NO_CALLBACK_URL`, `ErrNotifyInProgress` → 409 `NOTIFY_IN_PROGRESS` (contracts/admin-api.md).
- [ ] T007 [P] Add `SignCallback(secret []byte, ts int64, body []byte) string`, returning hex HMAC-SHA256 over `ts + "." + body`, in internal/security/callback_sign.go. Write a unit test with a fixed vector in internal/security/callback_sign_test.go.
- [ ] T008 [P] Harden URL handling in internal/security/ssrf.go:
  - Add `ValidateCallbackURL(raw string, allowHTTP bool) error`. It wraps `ValidateWebhookURL`, then adds: length ≤ 2048, reject host `localhost`, reject IP-literal hosts inside `blockedPrefixes` or non-global (research.md R7).
  - Add `NewSSRFSafeClientNoRedirect`, whose `CheckRedirect` returns `http.ErrUseLastResponse`.
  - Cover both in internal/security/ssrf_test.go.
- [ ] T009 Write integration test test/integration/merchant_callback_schema_test.go covering:
  - Default fill from the merchant on insert (inbound and outbound).
  - An explicit `callback_url` is kept.
  - Back-fill leaves non-NULL values unchanged.
  - Enqueue fires only for notifiable statuses and only on change.
  - A repeated status does not duplicate the job (unique `event_key`).
  - Each new partial-refund amount creates a new job.
  - No job when `callback_url` is empty.
  - A second `SENDING` row for the same transaction violates the partial unique index.
- [ ] T010 Create internal/repository/postgres/merchant_callback_repo.go with `MerchantCallbackRepository`. Methods:
  - `GetInboundTarget(id)` and `GetOutboundTarget(id)`: return the row fields needed for the payload, plus `callback_url`, `merchant_id` and the decrypted-later `webhook_secret_enc` joined from `merchants.accounts`.
  - `RecordAttempt(ctx, callbackID, attempt CallbackAttempt)`: inserts into `merchant_callback_attempts`, `response_body` truncated per data-model.md `merchant_callback_attempts.response_body`.
  - `FinishAttempt(ctx, callbackID, state, httpStatus, errText, nextAttemptAt)`: updates `attempt_count`, `last_http_status`, `last_error`, `state`, `next_attempt_at`, `locked_until=NULL` and `updated_at`.
- [ ] T011 Create the sender in internal/service/merchant_callback.go:
  - `CallbackSender.Send(ctx, job MerchantCallback, target)` builds the JSON body per contracts/merchant-callback.md, using `status_at_event` from the job and current amounts (research.md R6).
  - It decrypts the secret with `security.DecryptAES256GCM(AESMasterKey, …)`. If there is no secret, it returns error `NO_SIGNING_SECRET` without any HTTP call.
  - It signs with `SignCallback` and sets the headers `X-Callback-Id`, `X-Callback-Timestamp`, `X-Callback-Signature`, `User-Agent` and `Content-Type`.
  - It POSTs with the no-redirect SSRF client and maps the outcome to `(httpStatus, errText, durationMs, responseBody)`. Error codes: `HTTP_<code>`, `TIMEOUT`, `REDIRECT_NOT_FOLLOWED`, `BLOCKED_ADDRESS`, `CONNECTION_ERROR`.
- [ ] T012 Unit-test the sender with `httptest.Server` in internal/service/merchant_callback_test.go:
  - The signature verifies.
  - The headers are present.
  - 2xx counts as success.
  - 500, 302 and timeout map to the right error codes.
  - A missing secret means no request is made.
  - The outbound body has no account number.

**Checkpoint**: Schema migrated, sender works in isolation. User stories can start.

---

## Phase 3: User Story 1 - Each transaction records where its callback goes (Priority: P1) 🎯 MVP

**Goal**: Every payment and settlement/disbursement stores its callback address. Merchants can pass their own, and operators can see it.

**Independent Test**: quickstart.md scenarios 1–5. Create payments with and without `callback_url`, try an invalid one, change the merchant default, and insert an outbound row.

### Tests for User Story 1

- [ ] T013 [P] [US1] Add handler/service tests in internal/handler/payment_handler_test.go (or the existing service test file):
  - A valid `callback_url` is passed through.
  - An invalid one returns 400 `VALIDATION_ERROR`, and the vendor dispatcher is not called.
  - When omitted, it stays empty, so the DB default applies.
- [ ] T014 [P] [US1] Extend test/integration/admin_query_repo_test.go to assert that `callback_url` is returned for inbound and outbound list items

### Implementation for User Story 1

- [ ] T015 [US1] Add `CallbackURL string \`json:"callback_url,omitempty"\`` to `domain.Transaction` in internal/domain/payment.go, per data-model.md `transaction.inbound.callback_url`
- [ ] T016 [US1] Include `callback_url` in internal/repository/postgres/payment_repo.go:
  - `CreateTransactionWithOutbox` INSERT: send NULL when empty so the trigger fills it.
  - `txSelect`, `getTransaction` and `ListByMerchantKeyset`: SELECT and Scan it with `COALESCE(callback_url, '')`.
- [ ] T017 [US1] Add `CallbackURL` to `CreatePaymentInput` in internal/service/payment_service.go. Validate it with `security.ValidateCallbackURL(url, appEnv == "development")` **before** `channels.Dispatch`, wrapping errors as `domain.ErrValidation`. Copy it into `txData`. Thread an `allowHTTPCallback bool` into `NewPaymentService` and update its callers in cmd/api/main.go.
- [ ] T018 [US1] Add `CallbackURL string \`json:"callback_url"\`` to `createPaymentRequest` and pass it to the service in internal/handler/payment_handler.go
- [ ] T019 [P] [US1] Add `CallbackURL string \`json:"callback_url"\`` to `TxListItem` and `OutboundListItem` in internal/domain/admin_query.go
- [ ] T020 [US1] Select `COALESCE(callback_url,'')` in the inbound and outbound list queries and scans in internal/repository/postgres/admin_query_repo.go
- [ ] T021 [P] [US1] Document `callback_url` on the create-payment request and on transaction responses in internal/docs/openapi.yaml, per contracts/merchant-payment-api.md. Keep internal/docs/openapi_test.go passing.
- [ ] T022 [US1] In web/dashboard/js/pages/transaksi.js, show the callback URL as a tooltip on both tabs. Use a small "🔗" marker in the Order ID / Ref column. Escape it with `esc`.

**Checkpoint**: US1 complete. Every new transaction has a visible callback address, and nothing is sent yet.

---

## Phase 4: User Story 2 - Operator re-sends a callback manually with a "Notify" button (Priority: P1)

**Goal**: A Notify button on the Incoming and Outgoing tabs sends the current status to `callback_url` and shows the result right away.

**Independent Test**: quickstart.md scenarios 8–12 and 14. Press Notify against a test receiver (200, 503), on a transaction without a URL, twice concurrently, and without the ADMIN role.

### Tests for User Story 2

- [ ] T023 [P] [US2] Write integration test test/integration/merchant_callback_notify_test.go against an `httptest` receiver:
  - The manual notify job/attempt rows match data-model.md (`merchant_callbacks.trigger`=MANUAL, `.max_attempts`=1, `.actor` set).
  - Concurrent `StartManual` → one succeeds and one returns `ErrNotifyInProgress`.
  - Success moves pending AUTO jobs with the same `event_key` to SUPERSEDED.
  - Empty URL → `ErrNoCallbackURL`.
- [ ] T024 [P] [US2] Write route test internal/router/admin_routes_test.go: the notify routes exist and require the ADMIN role (403 without it)
- [ ] T025 [P] [US2] Write node tests web/tests/callback.test.js for the result-message helper. Cases: SENT, FAILED, 409 and 422 texts per contracts/dashboard-ui.md.

### Implementation for User Story 2

- [ ] T026 [US2] Add `StartManual(ctx, direction, txID, statusNow, callbackURL, actor)` to internal/repository/postgres/merchant_callback_repo.go. It inserts a job with `state='SENDING'`, `trigger='MANUAL'`, `max_attempts=1`, `event_key='MANUAL:<id>'` and `locked_until=now()+lease`. A unique violation on the SENDING partial index maps to `domain.ErrNotifyInProgress`. Fields per data-model.md `merchant_callbacks.state`, `.trigger`, `.max_attempts`, `.event_key`, `.locked_until`.
- [ ] T027 [US2] Add `SupersedePending(ctx, direction, txID, statusAtEvent)` to internal/repository/postgres/merchant_callback_repo.go. It sets AUTO jobs whose state is PENDING and whose `status_at_event` matches to `SUPERSEDED` (FR-019).
- [ ] T028 [US2] Implement `CallbackNotifier.Notify(ctx, direction, txID, actor)` in internal/service/merchant_callback.go:
  - Load the target and return `ErrNoCallbackURL` if it has none.
  - Call `StartManual`, then `Sender.Send`, `RecordAttempt` and `FinishAttempt` (SENT or FAILED).
  - On SENT, call `SupersedePending`.
  - Return the result struct from contracts/admin-api.md.
- [ ] T029 [US2] Create internal/handler/admin_callback_handler.go with `NotifyInbound` and `NotifyOutbound`:
  - Parse `:id` as a UUID (400 otherwise).
  - Build `actor` as `role=<X-Admin-Role>;ip=<c.IP()>;req=<request id>` (research.md R8).
  - Call the notifier and return 200 with the result body.
- [ ] T030 [US2] Register `POST /transactions/:id/notify` and `POST /outbound/:id/notify` in the existing admin group in internal/router/admin_routes.go. Add `AdminCallbackHandler` to `Dependencies` in internal/router/router.go.
- [ ] T031 [US2] Wire the notifier in cmd/api/main.go: the no-redirect SSRF client with `callback_timeout`, `MerchantCallbackRepository`, `AESMasterKey`, and the handler passed into router deps
- [ ] T032 [P] [US2] Create web/dashboard/js/callback.js with pure helpers: `notifyResultText(result | ApiError)` and `canNotify(row)`, per contracts/dashboard-ui.md
- [ ] T033 [US2] Update web/dashboard/js/pages/transaksi.js:
  - Add a `notify` entry to `ACTIONS`, with dialog text from contracts/dashboard-ui.md and path `/transactions/:id/notify`.
  - Add the Notify button to `actionCell`, disabled with a tooltip when `!canNotify(r)`.
  - Add an `Aksi` column to the Outgoing table with only Notify, path `/outbound/:id/notify`.
  - Show the result text after confirming, using `openInfoDialog` or the dialog message.
  - Reload the active tab.
  - Make sure outgoing clicks are wired to `runTxAction`, with an outgoing-aware reload.
- [ ] T034 [P] [US2] Document both notify endpoints in internal/docs/openapi.yaml per contracts/admin-api.md

**Checkpoint**: US2 complete. Operators can resend callbacks by hand on both tabs.

---

## Phase 5: User Story 4 - Automatic callback on status change (Priority: P1)

**Goal**: The worker delivers queued jobs automatically, with retries per research.md R3, and recovers jobs left in expired leases.

**Independent Test**: quickstart.md scenarios 6, 7, 15 and 16. Move a payment to SUCCESS: the receiver gets a signed POST within about 2 s. A failing receiver gives a retry schedule, then FAILED after 6 attempts.

### Tests for User Story 4

- [ ] T035 [P] [US4] Write integration test test/integration/merchant_callback_dispatch_test.go covering:
  - `ClaimDue` claims only due PENDING jobs and sets SENDING plus `locked_until`.
  - Two concurrent claimers never get the same job (`SKIP LOCKED`).
  - Failure reschedules per `CallbackRetrySchedule`.
  - The 6th failure gives FAILED.
  - `SweepExpiredLeases`: AUTO → PENDING, MANUAL → FAILED `LEASE_EXPIRED`.
  - End-to-end: a status UPDATE produces a job, the dispatcher sends to the `httptest` receiver, and the job ends SENT.
- [ ] T036 [P] [US4] Unit-test the retry delay helper `nextAttemptAt(attemptCount, now)` in internal/service/merchant_callback_test.go

### Implementation for User Story 4

- [ ] T037 [US4] Add `ClaimDue(ctx, limit, lease)` to internal/repository/postgres/merchant_callback_repo.go: `UPDATE … SET state='SENDING', locked_until=now()+lease WHERE id IN (SELECT id … WHERE state='PENDING' AND next_attempt_at <= now() ORDER BY next_attempt_at LIMIT $1 FOR UPDATE SKIP LOCKED) RETURNING …`. Fields per data-model.md `merchant_callbacks.state`, `.next_attempt_at`, `.locked_until`.
- [ ] T038 [US4] Add `SweepExpiredLeases(ctx)` to internal/repository/postgres/merchant_callback_repo.go. Expired AUTO jobs go back to PENDING, or FAILED when `attempt_count >= max_attempts`. Expired MANUAL jobs become FAILED with `last_error='LEASE_EXPIRED'` (data-model.md state transitions).
- [ ] T039 [US4] Implement `CallbackDispatcher.DispatchBatch(ctx)` in internal/service/merchant_callback.go:
  - Sweep expired leases, then claim due jobs.
  - For each job: load the target, `Send`, `RecordAttempt`, and `FinishAttempt` as SENT, or as PENDING with `nextAttemptAt`, or as FAILED when attempts are exhausted.
  - Send concurrently with a bounded worker pool (≤ 10).
  - Log each outcome with the existing zerolog logger.
- [ ] T040 [US4] Wire it in cmd/worker/main.go:
  - Replace the discarded `_ = security.NewSSRFSafeClient(...)` with the no-redirect client.
  - Construct `MerchantCallbackRepository`, `CallbackSender` and `CallbackDispatcher`.
  - Add a `callback_poll_interval` ticker case that calls `DispatchBatch`.
- [ ] T041 [P] [US4] Add Prometheus counters `merchant_callback_attempts_total{direction,result}` and a pending-jobs gauge in internal/observability/metrics.go, and increment them from the dispatcher and notifier
- [ ] T042 [P] [US4] Document the merchant-facing callback (headers, signature, bodies, retry schedule) from contracts/merchant-callback.md in docs/merchant-callback.md

**Checkpoint**: US4 complete. Merchants get callbacks without operator action, and Notify (US2) is the fallback.

---

## Phase 6: User Story 3 - Callback delivery history per transaction (Priority: P2)

**Goal**: Operators see every attempt for a transaction, and the latest result on each list row.

**Independent Test**: quickstart.md scenario 13. After two manual notifies (one OK, one failing), the badge shows the latest result and the history dialog lists both attempts with full details.

### Tests for User Story 3

- [ ] T043 [P] [US3] Extend test/integration/admin_query_repo_test.go:
  - `last_callback` is null when nothing was ever sent, and is the newest job otherwise (lateral join).
  - The history query returns jobs newest first, with their attempts ordered by `attempt_no`.
- [ ] T044 [P] [US3] Add badge-helper cases (`callbackBadge(last_callback)`: SENT/FAILED/PENDING/SENDING/null) to web/tests/callback.test.js

### Implementation for User Story 3

- [ ] T045 [US3] Add `History(ctx, direction, txID)` to internal/repository/postgres/merchant_callback_repo.go. It returns jobs with their attempts, using the index `(direction, transaction_id, created_at DESC)` from data-model.md §3.
- [ ] T046 [US3] Add `LastCallback *CallbackSummary \`json:"last_callback"\`` to `TxListItem` and `OutboundListItem` in internal/domain/admin_query.go
- [ ] T047 [US3] Add `LEFT JOIN LATERAL (SELECT state, last_http_status, updated_at FROM transaction.merchant_callbacks WHERE direction=… AND transaction_id=t.id ORDER BY created_at DESC LIMIT 1)` to the inbound and outbound list queries in internal/repository/postgres/admin_query_repo.go (research.md R9). Scan it into `LastCallback`.
- [ ] T048 [US3] Add `HistoryInbound` and `HistoryOutbound` to internal/handler/admin_callback_handler.go, with the response shape from contracts/admin-api.md (`callback_url` + items with attempts)
- [ ] T049 [US3] Register `GET /transactions/:id/callbacks` and `GET /outbound/:id/callbacks` in internal/router/admin_routes.go, and extend internal/router/admin_routes_test.go
- [ ] T050 [P] [US3] Add `callbackBadge(last)` and `callbackHistoryHtml(data)` (escaping all merchant-supplied text) to web/dashboard/js/callback.js
- [ ] T051 [US3] Update web/dashboard/js/pages/transaksi.js:
  - Add a `Callback` column on both tabs with a badge button (`data-callbacks`).
  - On click, fetch history and open `openInfoDialog` titled "Riwayat callback", with the empty state "Belum ada callback yang dikirim."
- [ ] T052 [P] [US3] Add badge colours for the callback states in web/dashboard/pages.css if the existing badge classes do not cover them
- [ ] T053 [P] [US3] Document both history endpoints and the `last_callback` list field in internal/docs/openapi.yaml

**Checkpoint**: All stories are functional and independently testable.

---

## Phase 7: Polish & Cross-Cutting Concerns

- [ ] T054 [P] Update README.md (feature overview, new config keys) and web/README.md (Notify + history UI)
- [ ] T055 Run `go vet ./...`, `go test -race ./internal/...`, `go test -tags=integration ./test/integration/...` and `cd web && npm test`, then fix failures
- [ ] T056 Security review of the sender and notify path:
  - The secret never appears in logs or attempt rows.
  - `response_body` is truncated.
  - Dashboard HTML is escaped.
  - The SSRF block is active outside development.
- [ ] T057 Walk through every scenario in specs/001-merchant-callback-notify/quickstart.md and tick them off

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: none.
- **Foundational (Phase 2)**: depends on T001, and blocks every story.
  - T003 → T004, T009, T010.
  - T005, T007 and T008 → T011.
  - T010 and T011 → T012.
- **US1 (Phase 3)**: after Phase 2.
- **US2 (Phase 4)**: after Phase 2. It reads `callback_url` through the target query from T010, so it does not need US1's Go changes. The UI task T033 builds on T022 in the same file, so do it after T022.
- **US4 (Phase 5)**: after Phase 2. It is independent of US2 in code. FR-019 supersede (T027) only interacts with AUTO jobs at runtime.
- **US3 (Phase 6)**: after Phase 2. It only shows data once US2 or US4 has produced jobs. T051 touches the same file as T033, so do it after T033.
- **Polish (Phase 7)**: after all stories.

### Same-file sequencing (not parallel)

- internal/repository/postgres/merchant_callback_repo.go: T010 → T026 → T027 → T037 → T038 → T045
- internal/service/merchant_callback.go: T011 → T028 → T039
- web/dashboard/js/pages/transaksi.js: T022 → T033 → T051
- internal/domain/admin_query.go: T019 → T046; admin_query_repo.go: T020 → T047
- internal/docs/openapi.yaml: T021 → T034 → T053
- internal/router/admin_routes.go: T030 → T049

### Within Each User Story

Tests first (and failing) → domain/repo → service → handler/route → wiring → UI → docs.

---

## Parallel Example: Foundational

```text
After T003/T004:
Task: "T005 domain types in internal/domain/merchant_callback.go"
Task: "T006 errors in internal/domain/payment.go + internal/handler/errors.go"
Task: "T007 SignCallback in internal/security/callback_sign.go"
Task: "T008 ValidateCallbackURL + no-redirect client in internal/security/ssrf.go"
```

## Parallel Example: User Story 2

```text
Task: "T023 integration test test/integration/merchant_callback_notify_test.go"
Task: "T024 route test internal/router/admin_routes_test.go"
Task: "T025 node tests web/tests/callback.test.js"
Task: "T032 helpers web/dashboard/js/callback.js"
```

## Parallel Example: User Story 4

```text
Task: "T035 integration test test/integration/merchant_callback_dispatch_test.go"
Task: "T036 retry helper unit test internal/service/merchant_callback_test.go"
Task: "T041 metrics in internal/observability/metrics.go"
Task: "T042 merchant docs docs/merchant-callback.md"
```

---

## Implementation Strategy

### MVP First

1. Phases 1–2 (schema + sender).
2. Phase 3 (US1): every transaction carries its callback address. **Validate** with quickstart 1–5.
3. Phase 4 (US2): Notify button. This is already the user's core request: the column plus manual re-send. **Validate** with quickstart 8–12 and 14.

### Incremental Delivery

4. Phase 5 (US4): automatic delivery. Deploy the worker. **Validate** with quickstart 6, 7, 15 and 16.
5. Phase 6 (US3): history and badges. **Validate** with quickstart 13.
6. Phase 7: polish and the full quickstart.

Deployment note: the migration (T003) creates the enqueue trigger, so jobs start piling up as `PENDING` as soon as it runs. They stay queued harmlessly until the US4 worker is deployed. Either ship US4 in the same release as the migration, or accept that queued jobs are delivered (latest-first ordering is not guaranteed) once the worker starts.

---

## Notes

- [P] = different files, no dependency on unfinished tasks.
- Every task that touches a constrained column cites `data-model.md` `Entity.field`. data-model.md is the source of truth for types, enums and limits.
- Commit after each task or logical group.
