# Feature & Implementation Checklist (`payment-aggregator`)

> Panduan status fitur super-detail untuk AI Agent & Engineer.  
> **LOCKED RULE**: Setiap kode/fitur baru **WAJIB** disertai unit test (`*_test.go`) untuk happy path & error path. Tandai `[x]` hanya jika sudah diimplementasikan **dan** lolos `go build ./...` + `go test -race ./...`.

---

## 1. Infrastructure, Docker & Database
- [x] `go.mod` & pinned dependencies (`Fiber v2`, `sonic`, `pgx/v5`, `go-redis/v9`, `nats.go`, `zerolog`, `gobreaker/v2`)
- [x] Multi-stage `deployments/Dockerfile` (`api` & `worker`, `distroless/static-debian12:nonroot`)
- [x] `docker-compose.yml` (`postgres`, `pgbouncer`, `redis`, `nats`, `api`, `worker`, `prometheus`, `k6`)
- [x] `Makefile` (`up`, `up-dev`, `up-obs`, `down`, `down-dev`, `build`, `test`, `test-integration`, `loadtest`)
- [x] Air live-reload development setup (`.air.toml`, `.air.worker.toml`, `docker-compose.dev.yml`, `Dockerfile` target `dev`)
- [x] Database migrations (`000001_init_schema`, `000002_indexes_and_partitions`, `000003_materialized_views`)
- [ ] Docker log rotation di `docker-compose.yml` (`logging: driver: json-file`, `max-size: "50m"`, `max-file: "5"`) agar disk tidak penuh saat load test
- [ ] Seed script merchant dev (`deployments/seed/seed.sql` / `cmd/seed/main.go`) dengan `hmac_secret_enc` terenkripsi AES-256-GCM
- [ ] Otomatisasi pembuatan partisi bulanan `transactions_YYYY_MM` (`pg_partman` atau scheduled SQL job)
- [ ] Refresh terjadwal `mv_monthly_settlement` (`REFRESH MATERIALIZED VIEW CONCURRENTLY`)

---

## 2. Security & Auth Middleware
- [x] `internal/security/crypto.go` (AES-256-GCM, SHA-256, constant-time HMAC-SHA256)
- [x] `internal/security/ssrf.go` (`ValidateWebhookURL` + `net.Dialer.Control` IP blocker)
- [x] `internal/middleware/request_id.go` (`X-Request-ID`, `X-Correlation-ID`, standard error envelope)
- [x] `internal/middleware/auth_hmac.go` (API Key, HMAC-SHA256, `X-Timestamp` skew, `X-Nonce` Redis `SETNX`)
- [x] `internal/middleware/rbac_abac.go` (`RequireInternalCIDR`, `RequireRole`)
- [x] `internal/middleware/idempotency.go` (`Idempotency-Key` Redis lock + body SHA-256 hash + PG fallback)
- [ ] Cache Redis/in-memory untuk `GetMerchantByAPIKey` di `auth_hmac.go` (menghindari query DB per request di 50k TPS)
- [ ] Unit test middleware (`auth_hmac_test.go`, `idempotency_test.go` untuk skenario `401`, `409`, `422`, dan `rbac_abac_test.go`)

---

## 3. Core Payment API & Routing
- [x] Modular router (`internal/router/{router,payment_routes,report_routes,webhook_routes,admin_routes}.go`)
- [x] `POST /v1/payments` (create payment + `PENDING_AMBIGUOUS` saat timeout + outbox `PAYMENT_CREATED`)
- [x] `GET /v1/payments` (keyset/cursor pagination + isolasi `merchant_id`)
- [x] `GET /v1/payments/:id` (detail transaksi + IDOR guard `WHERE id = $1 AND merchant_id = $2`)
- [x] `POST /v1/payments/:id/cancel` (state transition guard + cancel ke vendor)
- [x] `POST /v1/payments/:id/refunds` (partial & full refund + validasi sisa saldo)
- [x] `GET /v1/reports/monthly` & `GET /v1/reports/quarterly` (Read Replica query)
- [x] `POST /v1/:vendor/circuit` (`FORCE_OPEN` / `RESET` circuit breaker)
- [x] Interactive Swagger UI (`GET /docs`) & OpenAPI 3.0.3 spec (`GET /docs/openapi.yaml`) dengan unit test (`internal/docs/docs_test.go`)
- [ ] Validasi input lebih ketat (enum `channel`, format `currency` 3-huruf ISO-4217, panjang `order_id` max 64)

---

## 4. Vendor Adapters & Resilience
- [x] `internal/resilience/retry.go` (Exponential backoff + Full Jitter untuk transient error)
- [x] `internal/resilience/circuit_breaker.go` (`sony/gobreaker/v2` per vendor + manual override)
- [x] `internal/resilience/bulkhead.go` (Bounded channel semaphore per vendor)
- [x] `internal/adapter/provider/registry.go` (Bulkhead → CircuitBreaker → Retry pipeline)
- [x] `internal/adapter/provider/xendit/` (`CreatePayment`, `GetPaymentStatus`, `CancelPayment`, `RefundPayment`, `VerifyWebhook`, `ParseWebhook`)
- [x] `internal/adapter/provider/doku/` (`CreatePayment`, `GetPaymentStatus`, `RefundPayment`, DOKU HMAC signature)
- [ ] Failover routing otomatis antar vendor (misal DOKU `Open` → fallback ke Xendit jika kanal mendukung)
- [ ] Unit test mapper & signature verification Xendit/DOKU (`xendit_test.go`, `doku_test.go` pakai `httptest`)

---

## 5. Async Worker, Outbox & Reconciliation
- [x] `internal/broker/nats/jetstream.go` (JetStream stream `PAYMENTS` untuk `payments.events.>`)
- [x] `internal/repository/postgres/outbox_repo.go` (query `FOR UPDATE SKIP LOCKED` + `MarkPublished` / `MarkRetry`)
- [x] `internal/service/reconciliation_service.go` (polling `PENDING` / `PENDING_AMBIGUOUS` > 2 menit)
- [x] `cmd/worker/main.go` (Outbox relay ticker + Reconciliation ticker)
- [ ] Bungkus `FetchPendingBatch` + publish + `MarkPublished`/`MarkRetry` dalam satu transaksi DB (`Begin`..`Commit`) agar aman multi-pod
- [ ] NATS JetStream consumer di `cmd/worker/main.go` untuk mengirim HTTP webhook ke `merchants.webhook_url` memakai `NewSSRFSafeClient` + HMAC signature
- [ ] `POST /v1/xendit/webhook` & `POST /v1/doku/webhook` end-to-end test dengan simulasi callback Xendit & DOKU

---

## 6. Logging, Audit Trail & High-Throughput Log Pipeline
- [x] `internal/observability/logger.go` (Setup dasar `zerolog` JSON ke `stdout` dengan `RFC3339Nano` & field `service`)
- [x] `internal/middleware/logger.go` (Access log JSON dengan `request_id`, `correlation_id`, `merchant_id`, `method`, `path`, `status_code`, `latency_ms`)
- [ ] **Non-blocking / Async Log Writer (`zerolog/diode`)**: Bungkus `os.Stdout` dengan `diode.NewWriter` agar write stdout/Docker log driver yang lambat tidak pernah memblokir goroutine 50k TPS
- [ ] **Log Sampling di Production**: Terapkan `zerolog.BurstSampler` pada access log `2xx` di `APP_ENV=production`, sambil tetap mencatat **100%** log `4xx`, `5xx`, dan event perubahan status transaksi
- [ ] **Skip Health/Metrics Probe Logs**: Abaikan access log untuk `/healthz`, `/readyz`, `/metrics` agar scrape Prometheus/Kubernetes tidak membanjiri log
- [ ] **PII & Secret Masking (`internal/observability/mask.go`)**: Helper masking untuk `email` (`b***@example.com`), `api_key` (`mrc_***`), `X-Signature`, `x-callback-token`, dan `payment_code`/VA sebelum dicetak di log error/debug
- [ ] **Enrich Field Error & Vendor di Log**: Tambahkan `vendor`, `error_type` (`VENDOR_TIMEOUT`, `VALIDATION_ERROR`, `DB_ERROR`, dll.), dan `err` pada `middleware/logger.go` serta log terstruktur saat retry/circuit-breaker trip di `registry.go`
- [ ] **Propagasi `correlation_id` ke `context.Context` → Outbox → Worker**: Simpan `correlation_id` di `context.Context`, ikutkan ke payload/metadata `outbox_events` & header NATS, lalu cetak di semua log `cmd/worker` (Outbox Relay, Webhook Dispatcher, Reconciliation)
- [ ] **Security & Audit Event Logs**: Log terstruktur khusus (level `WARN`/`ERROR`, tanpa sampling) untuk event keamanan: `TIMESTAMP_EXPIRED`, `INVALID_SIGNATURE`, `REPLAY_DETECTED`, `IDEMPOTENCY_CONFLICT`, SSRF block, dan perubahan manual Circuit Breaker (`/v1/:vendor/circuit`)
- [ ] **Centralized Log Stack di Docker (`observability` profile)**: Tambahkan `loki` + `promtail` (atau `grafana/otel-lgtm`) ke `docker-compose.yml` untuk query log JSON berdasarkan `correlation_id` / `request_id` / `merchant_id`
- [ ] **Unit Test Logging & Masking (`internal/observability/mask_test.go`)**: Pastikan fungsi masking tidak pernah membocorkan secret/PII dalam plaintext

---

## 7. Metrics, Profiling, Testing & CI/CD
- [x] `internal/observability/metrics.go` (Prometheus RED metrics & circuit breaker gauge)
- [x] `internal/observability/profiler.go` (Internal `pprof` server `:6060`)
- [x] Operational endpoints (`/healthz` graceful drain, `/readyz` DB+Redis+NATS ping, `/metrics`)
- [x] Unit test awal (`internal/security/crypto_test.go`, `internal/resilience/retry_test.go`)
- [ ] Full-stack integration test di `test/integration/payment_e2e_test.go` (jalankan migrasi SQL ke Testcontainers + test router HTTP penuh)
- [ ] `.github/workflows/ci.yml` (`golangci-lint`, `govulncheck`, `go test -race`, integration test, `k6` gate)
- [ ] Verifikasi `make up` + `make loadtest` (`k6_50k_tps.js`) + analisis CPU/Heap `pprof`
