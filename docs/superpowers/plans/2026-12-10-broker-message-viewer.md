# Penampil Pesan Broker dan Error Outbox Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Operator bisa membuka isi tiap pesan di stream NATS `PAYMENTS` dan melihat event outbox yang gagal dikirim, termasuk pesan errornya, dari dashboard.

**Architecture:** Isi pesan dibaca API langsung dari JetStream per sequence (`JetStreamContext.GetMsg`). Cara ini hanya membaca, tidak memasang consumer, dan tidak mengubah stream. Error relay sekarang dibuang worker. Error itu disimpan ke kolom baru `outbox_events.last_error` dan `last_attempt_at`, lalu dibaca lewat endpoint admin. Dashboard mendapat halaman baru `#/events` dengan dua tab, "Pesan stream" dan "Outbox", yang mengikuti pola `logs.js` (tabel cursor dan panel detail) serta tab `transaksi.js`.

**Tech Stack:** Go, Fiber v2, pgx v5, nats.go (JetStream), PostgreSQL, dashboard JS tanpa build step, `node --test`.

**Spec:** Tidak ada dokumen spec. Rencana ini diturunkan dari permintaan user pada 2026-12-10: "untuk ui, bagaimana saya bisa melihat isi dari pesannya? dan jika ada error saya juga bisa melihatnya", untuk panel Broker NATS di halaman Monitoring.

## Global Constraints

- Semua endpoint baru ada di grup `/v1/admin`, jadi otomatis kena `RequireInternalCIDR` dan `RequireRole(ADMIN)`. Payload berisi data pembayaran dan tidak boleh dibuka di luar grup ini.
- Nomor migrasi: `000013` sudah dipakai `specs/001-merchant-callback-notify`, jadi rencana ini memakai `000014_outbox_errors`. Kalau saat eksekusi `000013` belum ada di `main`, koordinasikan dulu. golang-migrate tidak akan menerapkan `000013` yang datang setelah `000014`.
- Hanya stream dalam allowlist yang bisa dibaca, yaitu `[]string{"PAYMENTS"}`, sama dengan sampler di `cmd/api/main.go`.
- Batas ukuran: `last_error` dipotong menjadi 1000 karakter. Data pesan di detail dipotong di 64 KiB (`truncated: true`). Preview di daftar dipotong di 200 karakter.
- Paging: `limit` default 25, maksimum 100. Di luar rentang itu, atau `before` yang tidak valid, mengembalikan 400 `ErrValidation`.
- Teks UI dalam Bahasa Indonesia. Semua isi pesan, subject, dan error dirender lewat `esc()`.

## Review Focus

1. **Sequence yang bolong** (pesan dihapus atau dipurge di tengah stream): daftar melewati sequence itu tanpa error dan tetap berisi `limit` pesan bila masih ada. Diuji di Task 3, `TestBrowserSkipsDeletedSeq`.
2. **Payload bukan JSON atau sangat besar:** ditampilkan sebagai teks dan dipotong di 64 KiB dengan tanda "(terpotong)". Diuji di Task 3, `TestBrowserNonJSONAndTruncate`.
3. **NATS mati atau JetStream nil saat API start:** endpoint pesan mengembalikan 503 `BROKER_UNAVAILABLE`. UI menampilkan pesan itu di tab "Pesan stream" dan tab Outbox tetap jalan. Diuji di Task 4, `TestBrokerHandlerUnavailable`.
4. **Payload berisi HTML atau `<script>`:** tampil sebagai teks dan tidak dieksekusi. Diuji di Task 5, `detail escapes html`.
5. **Stream kosong** (`FirstSeq=0, LastSeq=0`): daftar kosong, `next_before` = 0, dan UI menampilkan "Stream kosong". Diuji di Task 3, `TestBrowserEmptyStream`.

---

### Task 1: Simpan error relay outbox

**Files:**
- Create: `migrations/000014_outbox_errors.up.sql`, `migrations/000014_outbox_errors.down.sql`
- Create: `internal/service/outbox_relay.go`, `internal/service/outbox_relay_test.go`
- Modify: `internal/repository/postgres/outbox_repo.go` (`MarkRetry`, `MarkPublished`)
- Modify: `cmd/worker/main.go:84-97` (`relayOutbox` diganti `service.RelayOutbox`)
- Test: `test/integration/outbox_repo_test.go`

**Interfaces:**
- Produces:
  - Kolom `outbox_events.last_error TEXT NULL` dan `outbox_events.last_attempt_at TIMESTAMPTZ NULL`, plus index `idx_outbox_status_created ON outbox_events (status, created_at DESC, id DESC)`.
  - `func (r *OutboxRepository) MarkRetry(ctx context.Context, id uuid.UUID, nextRetry time.Time, errMsg string) error`
  - `type OutboxRelayStore interface { FetchPendingBatch(ctx context.Context, limit int) ([]domain.OutboxEvent, error); MarkPublished(ctx context.Context, id uuid.UUID) error; MarkRetry(ctx context.Context, id uuid.UUID, nextRetry time.Time, errMsg string) error }`
  - `type EventPublisher interface { Publish(ctx context.Context, subject string, data []byte) error }`
  - `func RelayOutbox(ctx context.Context, store OutboxRelayStore, pub EventPublisher, now time.Time) (published, failed int, lastErr error)`

- [ ] **Step 1: Write the failing unit test** in `internal/service/outbox_relay_test.go`

`TestRelayOutboxRecordsError`: fake store berisi 2 event (`EventType` `"payment.paid"` dan `"payment.expired"`). Fake publisher gagal untuk subject `payments.events.payment.expired` dengan `errors.New("nats: no responders available for request")`. Assert:
- `published == 1`, `failed == 1`, dan `lastErr` berisi `"no responders"`.
- Store mencatat `MarkPublished` untuk event pertama.
- Store mencatat `MarkRetry` untuk event kedua dengan `errMsg == "nats: no responders available for request"` dan `nextRetry == now.Add(5*time.Second)`.

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/service/ -run TestRelayOutbox -v`
Expected: FAIL, `undefined: RelayOutbox`

- [ ] **Step 3: Implement `RelayOutbox`** di `internal/service/outbox_relay.go`

Perilakunya sama dengan `relayOutbox` yang lama: batch 100, subject `"payments.events." + ev.EventType`, retry `now + 5s`. Bedanya, `err.Error()` diteruskan ke `MarkRetry`. Error dari `FetchPendingBatch` dikembalikan sebagai `lastErr` dengan `0, 0`.

- [ ] **Step 4: Run the unit test to verify it passes**

Run: `go test ./internal/service/ -run TestRelayOutbox -v`
Expected: PASS

- [ ] **Step 5: Migration and repository**

- `000014_outbox_errors.up.sql`: `ALTER TABLE outbox_events ADD COLUMN IF NOT EXISTS last_error TEXT, ADD COLUMN IF NOT EXISTS last_attempt_at TIMESTAMPTZ;` lalu buat index di atas. `down` menghapus index dan kedua kolom.
- `MarkRetry` menambah `last_error = left($3, 1000), last_attempt_at = NOW()`. Logika `status`/`retry_count` tetap.
- `MarkPublished` menambah `last_attempt_at = NOW()`. `last_error` dibiarkan supaya riwayat error tetap terlihat setelah event akhirnya terkirim.

- [ ] **Step 6: Integration test** `TestOutboxRepositoryRecordsError` di `test/integration/outbox_repo_test.go`

Pola mengikuti `admin_query_repo_test.go`: skip bila `TEST_DATABASE_DSN` kosong, dan cleanup memakai `aggregate_type = 'ITEST_OUTBOX'`.
- Insert 1 event, panggil `MarkRetry` dengan `strings.Repeat("x", 1500)`, lalu assert `length(last_error) = 1000`, `retry_count = 1`, dan `last_attempt_at IS NOT NULL`.
- Panggil `MarkRetry` 9 kali lagi, lalu assert `status = 'FAILED'`.

Run: `migrate ... up` (sesuai README), lalu `go test -tags integration ./test/integration/ -run TestOutboxRepository -v`
Expected: PASS

- [ ] **Step 7: Wire the worker**

Di `cmd/worker/main.go`, ticker memanggil `service.RelayOutbox(ctx, outboxRepo, js, time.Now())`. Bila `failed > 0`, tulis `log.Warn().Int("failed", failed).Err(lastErr).Msg("outbox relay failed")`. Hapus fungsi `relayOutbox` yang lama.

Run: `go build ./... && go vet ./cmd/worker/`
Expected: tanpa output error

- [ ] **Step 8: Commit**

```bash
git add migrations/000014_outbox_errors.* internal/service/outbox_relay*.go internal/repository/postgres/outbox_repo.go cmd/worker/main.go test/integration/outbox_repo_test.go
git commit -m "feat(outbox): simpan error relay ke outbox_events.last_error"
```

---

### Task 2: Query outbox untuk admin

**Files:**
- Create: `internal/domain/outbox.go`
- Modify: `internal/repository/postgres/outbox_repo.go` (`ListOutbox`, `GetOutbox`)
- Test: `test/integration/outbox_repo_test.go` (tambah test)

**Interfaces:**
- Consumes: kolom dari Task 1.
- Produces:
  ```go
  type OutboxFilter struct {
      Status   string     // "", "PENDING", "PUBLISHED", "FAILED"
      HasError bool       // hanya baris dengan last_error IS NOT NULL
      Before   *uuid.UUID // keyset: baris dengan (created_at, id) < baris ini
      Limit    int
  }
  type OutboxItem struct {
      ID            uuid.UUID       `json:"id"`
      AggregateType string          `json:"aggregate_type"`
      AggregateID   uuid.UUID       `json:"aggregate_id"`
      EventType     string          `json:"event_type"`
      Status        string          `json:"status"`
      RetryCount    int             `json:"retry_count"`
      LastError     *string         `json:"last_error"`
      LastAttemptAt *time.Time      `json:"last_attempt_at"`
      NextRetryAt   time.Time       `json:"next_retry_at"`
      CreatedAt     time.Time       `json:"created_at"`
      Payload       json.RawMessage `json:"payload,omitempty"` // hanya diisi GetOutbox
  }
  func (r *OutboxRepository) ListOutbox(ctx context.Context, f domain.OutboxFilter) ([]domain.OutboxItem, error) // urut created_at DESC, id DESC; tanpa payload
  func (r *OutboxRepository) GetOutbox(ctx context.Context, id uuid.UUID) (domain.OutboxItem, error)        // domain.ErrNotFound bila tidak ada
  ```

- [ ] **Step 1: Write the failing integration test** `TestOutboxRepositoryList`

Seed 3 event `ITEST_OUTBOX` dengan `created_at` berurutan t1 < t2 < t3: satu PUBLISHED, satu PENDING dengan `last_error`, satu FAILED dengan `last_error`. Assert:
- `ListOutbox({Limit: 2})` mengembalikan [t3, t2] dan `Payload == nil`.
- `ListOutbox({Before: &t2.ID, Limit: 2})` mengembalikan [t1].
- `ListOutbox({Status: "FAILED"})` mengembalikan 1 baris.
- `ListOutbox({HasError: true})` mengembalikan 2 baris.
- `GetOutbox(t1.ID).Payload` JSON-equal dengan yang di-seed.
- `GetOutbox(uuid.New())` mengembalikan `errors.Is(err, domain.ErrNotFound)`.

Filter `aggregate_type` tidak ada di API. Supaya test tidak tercampur data lain, test hanya memeriksa baris ber-`aggregate_type = 'ITEST_OUTBOX'` dari hasilnya. Seed `created_at` di masa depan (`NOW() + interval '1 day'`) supaya baris test berada di urutan teratas.

- [ ] **Step 2: Run to verify it fails**

Run: `go test -tags integration ./test/integration/ -run TestOutboxRepositoryList -v`
Expected: FAIL, `r.ListOutbox undefined`

- [ ] **Step 3: Implement `ListOutbox` and `GetOutbox`**

Keyset: `AND (created_at, id) < (SELECT created_at, id FROM outbox_events WHERE id = $n)`. `Before` yang tidak ada di tabel menghasilkan daftar kosong, bukan error.

- [ ] **Step 4: Run to verify it passes**

Run: `go test -tags integration ./test/integration/ -run TestOutboxRepository -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/domain/outbox.go internal/repository/postgres/outbox_repo.go test/integration/outbox_repo_test.go
git commit -m "feat(outbox): list dan detail outbox untuk admin"
```

---

### Task 3: Pembaca pesan stream JetStream

**Files:**
- Create: `internal/broker/nats/browser.go`
- Test: `internal/broker/nats/browser_test.go`
- Modify: `internal/domain/payment.go:24-33` (tambah `ErrBrokerUnavailable = errors.New("message broker unavailable")`)

**Interfaces:**
- Produces:
  ```go
  // Diimplementasikan oleh nats.JetStreamContext.
  type MsgReader interface {
      StreamInfo(stream string, opts ...natsgo.JSOpt) (*natsgo.StreamInfo, error)
      GetMsg(stream string, seq uint64, opts ...natsgo.JSOpt) (*natsgo.RawStreamMsg, error)
  }
  type StreamMessage struct {
      Seq       uint64              `json:"seq"`
      Subject   string              `json:"subject"`
      Time      time.Time           `json:"time"`
      Size      int                 `json:"size"`
      Headers   map[string][]string `json:"headers,omitempty"`   // hanya detail
      Data      json.RawMessage     `json:"data,omitempty"`      // detail, bila JSON valid
      DataText  string              `json:"data_text,omitempty"` // detail bila bukan JSON; di daftar berisi preview 200 karakter
      Truncated bool                `json:"truncated"`
  }
  type StreamPage struct {
      Stream     string          `json:"stream"`
      FirstSeq   uint64          `json:"first_seq"`
      LastSeq    uint64          `json:"last_seq"`
      Messages   []StreamMessage `json:"data"`
      NextBefore uint64          `json:"next_before"` // 0 = tidak ada halaman berikutnya
  }
  func NewBrowser(js MsgReader, streams []string) *Browser // js boleh nil
  func (b *Browser) List(ctx context.Context, stream string, before uint64, limit int) (StreamPage, error)
  func (b *Browser) Get(ctx context.Context, stream string, seq uint64) (StreamMessage, error)
  ```
- Error: `js == nil` atau error `StreamInfo`/`GetMsg` selain not-found mengembalikan `domain.ErrBrokerUnavailable` (dibungkus `%w`). Stream di luar allowlist mengembalikan `domain.ErrNotFound`. `Get` untuk seq yang tidak ada (`natsgo.ErrMsgNotFound`) mengembalikan `domain.ErrNotFound`. `seq == 0` mengembalikan `domain.ErrValidation`.

- [ ] **Step 1: Write the failing tests** di `browser_test.go` dengan fake `MsgReader` (map seq → `RawStreamMsg`)

- `TestBrowserListNewestFirst`: seq 1..5, `List("PAYMENTS", 0, 2)` mengembalikan seq [5,4] dan `NextBefore == 4`. `List(.., 4, 2)` mengembalikan [3,2]. `List(.., 2, 2)` mengembalikan [1] dengan `NextBefore == 0`. Data di daftar: `DataText` berisi preview, `Data == nil`, `Headers == nil`.
- `TestBrowserSkipsDeletedSeq`: seq 1..6 tanpa 4 dan 5 (fake mengembalikan `natsgo.ErrMsgNotFound`). `List(.., 0, 3)` mengembalikan [6,3,2].
- `TestBrowserEmptyStream`: `State{FirstSeq:0, LastSeq:0}` mengembalikan `Messages` kosong (bukan nil, supaya JSON `[]`) dan `NextBefore == 0`.
- `TestBrowserNonJSONAndTruncate`: `Get` untuk data `{"a":1}` mengembalikan `Data` = `{"a":1}` dan `DataText == ""`. Data `"plain text"` mengembalikan `DataText == "plain text"`. Data 70 KiB mengembalikan `len(DataText) == 65536` dan `Truncated == true`. JSON yang terpotong diperlakukan sebagai teks.
- `TestBrowserErrors`: `NewBrowser(nil, ...)` diikuti `List` mengembalikan `errors.Is(err, domain.ErrBrokerUnavailable)`. Stream `"OTHER"` mengembalikan `ErrNotFound`. `Get(.., 0)` mengembalikan `ErrValidation`. `Get` untuk seq yang hilang mengembalikan `ErrNotFound`.

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/broker/nats/ -run TestBrowser -v`
Expected: FAIL, `undefined: NewBrowser`

- [ ] **Step 3: Implement `browser.go`**

Algoritma `List`, yang tidak ditentukan oleh test saja:
```
start = LastSeq; if before > 0 && before-1 < start { start = before-1 }
probe dari start turun ke FirstSeq, berhenti bila sudah dapat limit pesan
  atau sudah memeriksa limit*4 seq (batas untuk celah besar);
lewati ErrMsgNotFound;
NextBefore = seq terakhir yang diperiksa bila masih > FirstSeq, selain itu 0
```

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/broker/nats/ -v`
Expected: PASS (termasuk test sampler yang sudah ada)

- [ ] **Step 5: Commit**

```bash
git add internal/broker/nats/browser*.go internal/domain/payment.go
git commit -m "feat(broker): baca pesan stream JetStream per sequence"
```

---

### Task 4: Endpoint admin broker dan outbox

**Files:**
- Create: `internal/handler/broker_handler.go`, `internal/handler/broker_handler_test.go`
- Modify: `internal/handler/errors.go` (map `ErrBrokerUnavailable` ke 503 `"BROKER_UNAVAILABLE"`)
- Modify: `internal/router/router.go` (field `BrokerHandler *handler.BrokerHandler` di `Dependencies`), `internal/router/admin_routes.go`, `internal/router/admin_routes_test.go`
- Modify: `cmd/api/main.go:110-117` dan pembentukan `Dependencies` (~baris 153)
- Modify: `internal/docs/openapi.yaml`

**Interfaces:**
- Consumes: `Browser.List/Get` (Task 3), `OutboxRepository.ListOutbox/GetOutbox` (Task 2).
- Produces:
  ```go
  type StreamBrowser interface {
      List(ctx context.Context, stream string, before uint64, limit int) (natsbroker.StreamPage, error)
      Get(ctx context.Context, stream string, seq uint64) (natsbroker.StreamMessage, error)
  }
  type OutboxReader interface {
      ListOutbox(ctx context.Context, f domain.OutboxFilter) ([]domain.OutboxItem, error)
      GetOutbox(ctx context.Context, id uuid.UUID) (domain.OutboxItem, error)
  }
  func NewBrokerHandler(streams StreamBrowser, outbox OutboxReader) *BrokerHandler
  ```
- Routes (semua di `admin`):
  - `GET /v1/admin/broker/streams/:stream/messages?before=<seq>&limit=` mengembalikan `StreamPage`.
  - `GET /v1/admin/broker/streams/:stream/messages/:seq` mengembalikan `StreamMessage`.
  - `GET /v1/admin/outbox?status=&has_error=1&before=<uuid>&limit=` mengembalikan `{"data": [...], "next_before": "<uuid>|"}`. `next_before` adalah id baris terakhir bila `len == limit`.
  - `GET /v1/admin/outbox/:id` mengembalikan `OutboxItem` dengan payload.

- [ ] **Step 1: Write the failing handler tests** (pola `newQueryApp` dan `call` di `admin_query_handler_test.go`)

- `TestBrokerHandlerMessages`: fake browser. `/broker/streams/PAYMENTS/messages?limit=2` mengembalikan 200, `body["data"]` panjangnya 2, dan `next_before` diteruskan. `/messages/3` mengembalikan 200 dengan `seq == 3`.
- `TestBrokerHandlerValidation`: `?limit=0`, `?limit=101`, `?before=abc`, `/messages/xyz`, `/outbox?status=NOPE`, dan `/outbox?before=not-uuid` masing-masing mengembalikan 400.
- `TestBrokerHandlerUnavailable`: fake browser mengembalikan `domain.ErrBrokerUnavailable`, endpoint mengembalikan 503 dan `body["error"]["code"] == "BROKER_UNAVAILABLE"`. Pada app yang sama, `/outbox` tetap 200.
- `TestBrokerHandlerOutbox`: `/outbox?has_error=1&limit=2` meneruskan `OutboxFilter{HasError: true, Limit: 2}` ke fake. Fake mengembalikan 2 baris, jadi `next_before` = id baris kedua. `/outbox/<uuid tak dikenal>` mengembalikan 404.

Di `admin_routes_test.go`, tambahkan `/v1/admin/outbox` ke daftar route yang wajib ditolak tanpa role ADMIN, mengikuti cara route lain diuji di sana.

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/handler/ ./internal/router/ -run "Broker|Admin" -v`
Expected: FAIL, `undefined: NewBrokerHandler`

- [ ] **Step 3: Implement handler, error mapping, routes, wiring**

Parsing query dilakukan di handler. Kesalahan parsing dikembalikan sebagai `handleDomainError(c, fmt.Errorf("%w: ...", domain.ErrValidation))`.

Di `main.go`, `natsbroker.NewBrowser(js, []string{"PAYMENTS"})` dibuat di blok `nc.JetStream()` yang sama dengan sampler. Bila `nc == nil` atau JetStream gagal, pakai `NewBrowser(nil, ...)` supaya route tetap terpasang dan menjawab 503. Outbox reader memakai `postgres.NewOutboxRepository(pools.Replica)`.

Dokumentasikan keempat route di `openapi.yaml`.

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./... `
Expected: PASS untuk semua paket non-integration

- [ ] **Step 5: Commit**

```bash
git add internal/handler/broker_handler*.go internal/handler/errors.go internal/router/ cmd/api/main.go internal/docs/openapi.yaml
git commit -m "feat(admin): endpoint pesan broker dan outbox"
```

---

### Task 5: Halaman dashboard "Event broker"

**Files:**
- Create: `web/dashboard/js/pages/events.js`, `web/dashboard/js/broker-data.js`
- Test: `web/tests/broker-data.test.js`
- Modify: `web/dashboard/js/app.js` (daftarkan `events` di `PAGES`), `web/dashboard/index.html` (link nav `#/events` "Event broker" setelah Monitoring), `web/dashboard/js/pages/broker.js` (tautan)
- Modify: `web/dashboard/js/api.js` hanya bila perlu. `adminGet` sudah cukup untuk semua GET.

**Interfaces:**
- Consumes: route dari Task 4.
- Produces (`broker-data.js`, murni tanpa DOM):
  - `outboxStatusClass(status: string): 'good'|'warning'|'critical'|'neutral'`. `PUBLISHED` menjadi good, `PENDING` warning, `FAILED` critical, selain itu neutral.
  - `payloadText(msg: {data?, data_text?}): string`. Bila ada `data`, hasilnya `JSON.stringify(data, null, 2)`. Selain itu `data_text`, atau `'—'`.
  - `messageDetailHTML(msg): string`. Isinya heading `#seq · subject · waktu`, header, dan `<pre>` payload dengan akhiran " (terpotong)" bila `truncated`. Semua nilai lewat `esc()`.
  - `outboxDetailHTML(item): string`. Isinya event_type, status, retry_count, `last_attempt_at`, blok `<pre class="error">` untuk `last_error` (hanya bila ada), lalu payload.

- [ ] **Step 1: Write the failing node tests** di `web/tests/broker-data.test.js`

- `outbox status class`: `PUBLISHED` → `good`, `PENDING` → `warning`, `FAILED` → `critical`, `X` → `neutral`.
- `payload text prefers json`: `payloadText({data:{a:1}})` → `'{\n  "a": 1\n}'`. `payloadText({data_text:'hi'})` → `'hi'`. `payloadText({})` → `'—'`.
- `detail escapes html`: `messageDetailHTML({seq:1, subject:'payments.events.x', time:'2026-12-10T00:00:00Z', data_text:'<script>alert(1)</script>'})` tidak mengandung `<script>` dan mengandung `&lt;script&gt;`.
- `detail marks truncated`: `truncated:true` membuat output mengandung `(terpotong)`.
- `outbox detail shows error`: item dengan `last_error:'nats: timeout'` menghasilkan output yang mengandung `nats: timeout`. Dengan `last_error:null`, output tidak mengandung `class="error"`.

- [ ] **Step 2: Run to verify it fails**

Run: `cd web && npm test`
Expected: FAIL, modul `broker-data.js` tidak ditemukan

- [ ] **Step 3: Implement `broker-data.js`**

- [ ] **Step 4: Run to verify it passes**

Run: `cd web && npm test`
Expected: PASS (termasuk test lama)

- [ ] **Step 5: Implement `pages/events.js`** (`render`, `destroy`; tanpa `update`)

- Tab mengikuti markup `transaksi.js` (`nav.tabs`, `role="tab"`, panel `hidden`). Tab Outbox dimuat saat pertama dibuka.
- Tab "Pesan stream" berisi `createCursorList` dengan kolom Seq, Waktu, Subject, Ukuran (`bytes()`), dan Preview (`data_text`, muted). `fetchPage(cursor)` memanggil `adminGet('/broker/streams/PAYMENTS/messages', {before: cursor, limit: 25})` dan mengembalikan `{items: res.data, next: res.next_before ? String(res.next_before) : ''}`. Toolbar punya tombol "Muat ulang". Info di atas tabel berisi "Seq {first_seq}–{last_seq}". Klik baris membuka `messageDetailHTML` dari `/broker/streams/PAYMENTS/messages/:seq` di panel `.detail`. Error 503 tampil di `msg` lewat mekanisme `createCursorList` yang sudah ada. Daftar kosong menampilkan "Stream kosong".
- Tab "Outbox" punya filter Status (Semua, PENDING, FAILED, PUBLISHED) dan checkbox "Hanya yang ada error". Saat halaman dibuka, filter default "Hanya yang ada error" dalam keadaan tercentang. Kolom: Dibuat, Event, Status (badge `outboxStatusClass`), Retry, Percobaan terakhir, dan Error (dipotong 80 karakter, muted). Klik baris membuka `outboxDetailHTML` dari `/outbox/:id`.
- `app.js`: `PAGES` mendapat `events`. Alias `broker` tetap ke `monitoring`.
- `broker.js`: di bawah `.note`, tambahkan `<a href="#/events">Lihat isi pesan dan error outbox →</a>`.

- [ ] **Step 6: Manual verification**

Jalankan API dan worker (lihat README). Buka `/dashboard/#/events` sebagai ADMIN:
1. Tab "Pesan stream" menampilkan 4 pesan (sama dengan KPI "Pesan tersimpan"). Klik satu pesan, dan payload JSON tampil rapi.
2. Hentikan NATS (`docker compose stop nats`) lalu buat 1 pembayaran. Tab Outbox (filter error) menampilkan event PENDING dengan error dari nats.go, misalnya `nats: connection closed`. Tab "Pesan stream" menampilkan pesan error 503, dan halaman lain tetap jalan.
3. Nyalakan NATS lagi. Dalam beberapa detik, event menjadi PUBLISHED, error terakhirnya masih terlihat di detail, dan pesan baru muncul di tab "Pesan stream".

- [ ] **Step 7: Commit**

```bash
git add web/dashboard/js/pages/events.js web/dashboard/js/broker-data.js web/tests/broker-data.test.js web/dashboard/js/app.js web/dashboard/index.html web/dashboard/js/pages/broker.js
git commit -m "feat(dashboard): halaman event broker (isi pesan dan error outbox)"
```

---

## Di luar cakupan (catatan)

- **Retensi stream:** `AddStream` di `internal/broker/nats/jetstream.go` tidak memberi batas `MaxAge`/`MaxMsgs`, dan consumer = 0. Pesan akan menumpuk terus. Ini memudahkan fitur ini, tetapi perlu keputusan terpisah.
- **Tombol "Kirim ulang" untuk outbox FAILED** (reset ke PENDING): tidak diminta, jadi tidak dibuat di sini.
- **Error di sisi consumer:** belum ada consumer, jadi belum ada error consume yang bisa ditampilkan.
