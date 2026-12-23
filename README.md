# Payment Gateway Aggregator (Go + PostgreSQL)

High-throughput Payment Gateway Aggregator berbasis **Go (Fiber v2)**, **PostgreSQL 16 + PgBouncer**, **Redis**, dan **NATS JetStream** untuk menghubungkan merchant ke berbagai vendor pembayaran (**Xendit**, **DOKU**).

Dokumen terkait:
- Spesifikasi teknis lengkap: [SPEC.md](../SPEC.md)
- Checklist progres & fitur: [CHECKLIST.md](./CHECKLIST.md)

---

## 1. Menjalankan Stack dengan Docker

Pastikan Docker & Docker Compose terpasang, lalu jalankan dari direktori `payment-aggregator/`:

```bash
# Jalankan stack utama (postgres, pgbouncer, redis, nats, api, worker)
make up

# Jalankan mode development dengan Air live-reload (otomatis rebuild saat .go / .yaml berubah)
make up-dev

# Sama seperti up-dev, tetapi memakai mock DOKU: tidak butuh kredensial vendor asli
make up-dev-mock

# Jalankan stack + Prometheus (observability profile)
make up-obs

# Lihat log realtime API & Worker
make logs

# Hentikan semua container dan hapus volume
make down
```

> **`POST /v1/payments` menjawab 503 `VENDOR_UNAVAILABLE` dengan `xendit status 401`?** `XENDIT_API_KEY` di `.env` kosong, salah, atau masih placeholder. Isi dengan key development dari dashboard Xendit (berawalan `xnd_development_`), atau pakai `make up-dev-mock`.

### Daftar Port & Akses Layanan Lokal

| Layanan | Host / Port | Keterangan |
| :--- | :--- | :--- |
| **API Server** | `http://localhost:8080` | Endpoint publik `/v1/*`, probes, & `/metrics` |
| **Swagger UI** | `http://localhost:8080/docs` | Dokumentasi interaktif OpenAPI 3.0.3 (bisa langsung *Try it out*) |
| **OpenAPI Spec** | `http://localhost:8080/docs/openapi.yaml` | File spesifikasi OpenAPI YAML |
| **Go pprof** | `http://localhost:6060/debug/pprof/` | Diagnostics CPU, heap, goroutine, mutex |
| **Prometheus** | `http://localhost:9090` | Aktif saat `make up-obs` |
| **PostgreSQL 16** | `localhost:5432` | DB `payment_aggregator`, user `aggregator`, pass `aggregator_secret` |
| **PgBouncer** | `localhost:6432` | Transaction pooler ke PostgreSQL |
| **Redis** | `localhost:6379` | Idempotency lock & anti-replay nonce |
| **NATS JetStream** | `localhost:4222` (client), `http://localhost:8222` (monitoring) | Event streaming & `/healthz` NATS |

### Build Image Docker

Semua image dibangun dari satu file multi-stage, [deployments/Dockerfile](deployments/Dockerfile). Pilih image dengan `--target`. Jalankan dari root project (konteks build = `.`):

| Target | Isi | Ukuran (terukur) |
| :--- | :--- | :--- |
| `api` | Binary `api` + `.config.toml` | ~40 MB (~9 MB terkompresi saat di-push/pull) |
| `worker` | Binary `worker` + `.config.toml` | ~36 MB (~8 MB terkompresi) |
| `tools` | Binary `migrate` & `seed` + folder `migrations/` | ~30 MB |
| `mock-doku` | Mock DOKU QRIS, hanya untuk lokal | ~15 MB |
| `dev` | Toolchain Go + Air untuk live-reload | ~734 MB, **jangan pernah di-push** |

**1. Build.** Commit dulu perubahan Anda, karena tag diambil dari hash commit terakhir:

```bash
TAG=$(git rev-parse --short HEAD)

for t in api worker tools; do
  docker build -f deployments/Dockerfile --target $t -t payment-aggregator-$t:$TAG . || break
done
```

Untuk satu image saja, misalnya `api`:

```bash
docker build -f deployments/Dockerfile --target api -t payment-aggregator-api:$TAG .
```

**2. Cek hasilnya.** Ukurannya harus mendekati tabel di atas:

```bash
docker images | grep payment-aggregator
docker history payment-aggregator-api:$TAG   # ukuran per layer
docker run --rm payment-aggregator-tools:$TAG   # harus mencetak "usage: migrate up | down | ..."
```

**3. Jalankan di lokal.** `api` dan `worker` butuh PostgreSQL, Redis, NATS, dan kredensial vendor, jadi jalankan lewat compose. Perintah ini membangun image sendiri dengan tag `latest`, lalu menjalankan migrasi:

```bash
make up
curl http://localhost:8080/readyz
```

**4. Push ke registry.** Ganti `REGISTRY` dengan alamat registry Anda:

```bash
REGISTRY=registry.example.com/payment-aggregator
docker login registry.example.com

for t in api worker tools; do
  docker tag payment-aggregator-$t:$TAG $REGISTRY/$t:$TAG
  docker push $REGISTRY/$t:$TAG
done
```

Saat deploy, jalankan image `tools` dengan argumen `up` (migrasi database) sebelum `api` dan `worker`.

Binary dikompilasi untuk `linux/amd64` (`GOARCH=amd64` di Dockerfile). Di mesin ARM (misalnya Apple Silicon), tambahkan `--platform linux/amd64` ke perintah `docker build`.

> Kalau `docker images` menunjukkan `payment-aggregator-api` berukuran ratusan MB, image itu berasal dari `make up-dev`. Mode dev menimpa target menjadi `dev`, sehingga image berisi seluruh toolchain Go. Build ulang dengan `--target api` sebelum push.

#### Kenapa image-nya sudah kecil

Dockerfile sudah memakai teknik-teknik berikut. Pertahankan semuanya saat mengubah Dockerfile:

1. **Multi-stage build.** Kompilasi dilakukan di stage `builder` (`golang:1.23-alpine`, ~370 MB). Image akhir hanya menyalin binary hasilnya, sehingga compiler, source code, dan module cache tidak ikut terbawa.
2. **Binary statis.** `CGO_ENABLED=0` menghasilkan binary yang tidak butuh libc, jadi bisa jalan di base image tanpa OS.
3. **Strip simbol debug.** `-ldflags="-s -w"` membuang tabel simbol dan DWARF (binary `api` turun dari ~49 MB menjadi ~35 MB, sebelum teknik nomor 7). `-trimpath` membuang path lokal dari binary.
4. **Base image distroless.** `gcr.io/distroless/static-debian12:nonroot` hanya ~2 MB: CA certificates, `/etc/passwd`, user non-root, tanpa shell dan tanpa package manager. Selain kecil, permukaan serangannya juga minimal.
5. **Satu image per proses.** `api`, `worker`, dan `tools` adalah target terpisah, jadi tiap image hanya membawa binary-nya sendiri.
6. **`.dockerignore`.** File [.dockerignore](.dockerignore) mencegah `.git`, `tmp/`, `.env`, `secrets/`, dan `*.pem` ikut terkirim sebagai konteks build. Tanpa file ini, `COPY . .` mengirim ratusan MB dan menyimpan rahasia di cache layer stage `builder`.

7. **Matikan inlining khusus `iasm`.** `-gcflags="github.com/cloudwego/iasm/...=-l"` mengecilkan tabel instruksi assembler JIT milik sonic: binary `api` turun dari ~35 MB menjadi ~26 MB. Package lain tidak terpengaruh, dan benchmark JSON menunjukkan kecepatan yang sama.

> Di Docker dengan containerd image store, `docker images` menjumlahkan ukuran terkompresi **dan** hasil ekstraknya. Image `api` yang tertulis ~40 MB sebenarnya ~29 MB setelah diekstrak. Bandingkan image hanya dengan cara ukur yang sama.

Isi terbesar image `api` adalah binary-nya sendiri (~26 MB); base distroless hanya ~2 MB dan sudah membawa CA certificates serta zoneinfo, jadi keduanya tidak perlu disalin lagi. Artinya, pengecilan selanjutnya harus menyasar **binary**, bukan base image.

#### Opsi untuk memperkecil lebih jauh

Opsi berikut **belum** diterapkan karena masing-masing punya konsekuensi. Angka diukur pada binary `api`:

| Opsi | Penghematan | Konsekuensi |
| :--- | :--- | :--- |
| Kompres binary dengan **UPX** (`upx --best`) | 35 MB → 10 MB (diukur sebelum teknik nomor 7) | Startup sedikit lebih lambat karena binary didekompresi ke RAM; memori tidak bisa dibagi antar proses; sebagian security scanner menandai binary UPX. Paling berguna kalau ukuran pull sangat krusial (edge, bandwidth terbatas). |
| Ganti `bytedance/sonic` dengan `encoding/json` | Belum diukur ulang; sebagian besar sudah didapat dari teknik nomor 7 | Encode/decode JSON lebih lambat. Sonic sengaja dipakai untuk throughput tinggi di Fiber dan handler. Lakukan benchmark/loadtest dulu sebelum mengganti. |
| Base `scratch` alih-alih distroless | ~2 MB | Harus menyalin CA certificates sendiri dan memakai `USER 65532:65532`. Penghematannya kecil, tidak sebanding. |

Contoh langkah UPX di stage `builder`:

```dockerfile
RUN apk add --no-cache upx && upx --best /out/api /out/worker
```

Yang **jangan** dilakukan karena justru membesarkan image: memakai `alpine`/`debian` sebagai runtime (menambah shell dan paket, 5–80 MB), menyalin seluruh `/src` ke image akhir, atau push image target `dev`.

---

## 2. Monitoring, Health Probes & Prometheus

### Health Probes & Metrics Endpoint
- **Liveness**: `curl -i http://localhost:8080/healthz` (mengembalikan `503` otomatis saat *graceful shutdown*).
- **Readiness**: `curl -i http://localhost:8080/readyz` (mengecek koneksi PostgreSQL, Redis, dan NATS).
- **Metrics**: `curl http://localhost:8080/metrics`

### Metrik Utama yang Diekspos
- `aggregator_http_requests_total{method, path, status, error_category}`
- `aggregator_http_request_duration_seconds`
- `aggregator_vendor_call_duration_seconds{vendor, operation, outcome}`
- `aggregator_circuit_breaker_state{vendor}` (`0=Closed`, `1=Half-Open`, `2=Open`)

### Akses Prometheus UI
1. Jalankan `make up-obs`.
2. Buka `http://localhost:9090`.
3. Contoh query PromQL:
   - **RPS per endpoint**: `rate(aggregator_http_requests_total[1m])`
   - **P95 Latency**: `histogram_quantile(0.95, sum(rate(aggregator_http_request_duration_seconds_bucket[1m])) by (le, path))`
   - **Status Circuit Breaker**: `aggregator_circuit_breaker_state`

### Mendaftarkan channel pembayaran

Channel menentukan vendor mana yang melayani pembayaran. Vendor dengan `priority` terkecil dicoba lebih dulu, dan hanya vendor di `VENDORS_ENABLED` yang bisa dipakai. `PUT` mengganti seluruh isi channel.

```bash
curl -X PUT localhost:8080/v1/admin/channels/VA_BCA \
  -H 'X-Admin-Role: ADMIN' -H 'Content-Type: application/json' \
  -d '{"name":"Virtual Account BCA","enabled":true,"vendors":[{"vendor_code":"XENDIT","priority":1,"enabled":true}]}'

curl -H 'X-Admin-Role: ADMIN' localhost:8080/v1/admin/channels
curl -X DELETE -H 'X-Admin-Role: ADMIN' localhost:8080/v1/admin/channels/VA_BCA
```

Untuk Xendit dan DOKU Checkout, begitu satu channel didaftarkan, daftarkan juga semua channel lain yang dipakai. Channel yang tidak terdaftar ditolak dengan 400. Manjo, Midtrans, dan DOKU QRIS tetap menerima `QRIS` tanpa didaftarkan.

Di Xendit, `QRIS` dan `VA_<bank>` (BCA, BNI, BRI, MANDIRI, PERMATA, BSI, BJB, CIMB, SAHABAT_SAMPOERNA) membatasi halaman invoice ke metode itu saja. Kode lain menampilkan semua metode yang aktif di akun.

Jika vendor menolak kredensial kita (401/403), pembayaran dialihkan ke vendor berikutnya di channel itu. Kalau tidak ada, API menjawab 503 `VENDOR_UNAVAILABLE`. Periksa API key vendor tersebut.

### Refund yang hasilnya belum pasti

Jika vendor tidak menjawab, refund disimpan sebagai `UNKNOWN` dan API menjawab 503 `REFUND_OUTCOME_UNKNOWN`. Untuk `DOKU_QRIS`, worker mengulanginya dengan nomor refund yang sama sampai hasilnya jelas. Untuk vendor lain, refund berikutnya pada pembayaran itu ditolak (409 `REFUND_UNRESOLVED`) sampai operator mengecek hasilnya di dashboard vendor lalu mencatatnya:

```sql
-- Daftar refund yang belum pasti
SELECT r.id, r.transaction_id, i.vendor_code, r.amount, r.last_error, r.updated_at
FROM transaction.refunds r JOIN transaction.inbound i ON i.id = r.transaction_id
WHERE r.status = 'UNKNOWN' OR (r.status = 'PENDING' AND r.updated_at < NOW() - INTERVAL '2 minutes');

-- Vendor TIDAK memproses refund
UPDATE transaction.refunds SET status = 'FAILED', updated_at = NOW()
WHERE id = '<refund_id>' AND status IN ('PENDING', 'UNKNOWN');

-- Vendor SUDAH memproses refund
WITH r AS (
  UPDATE transaction.refunds SET status = 'SUCCESS', updated_at = NOW()
  WHERE id = '<refund_id>' AND status IN ('PENDING', 'UNKNOWN')
  RETURNING transaction_id, amount)
UPDATE transaction.inbound i
SET refunded_amount = i.refunded_amount + r.amount, updated_at = NOW(),
    status = CASE WHEN i.refunded_amount + r.amount >= i.amount THEN 'REFUNDED' ELSE 'PARTIALLY_REFUNDED' END
FROM r WHERE i.id = r.transaction_id;
```

### Monitoring Worker & Callback Message Broker (NATS JetStream)

1. **NATS JetStream Monitoring (`:8222`)**:
   NATS sudah aktif dengan port monitoring `8222` (`-js -m 8222`):
   ```bash
   # Status kesehatan NATS
   curl -s http://localhost:8222/healthz

   # Statistik stream PAYMENTS & consumer lag (ack_pending, num_redelivered)
   curl -s "http://localhost:8222/jsz?streams=true&consumers=true"

   # Statistik koneksi aktif (api & worker) dan slow consumers
   curl -s http://localhost:8222/connz
   curl -s http://localhost:8222/varz
   ```

2. **Monitoring Backlog Outbox & Rekonsiliasi di PostgreSQL**:
   Karena event callback/webhook disimpan dulu di `outbox_events` sebelum dikirim ke NATS dan merchant:
   ```bash
   # Cek antrean & event gagal di outbox
   docker compose exec postgres psql -U aggregator -d payment_aggregator -c \
     "SELECT event_type, status, COUNT(*), MAX(retry_count) FROM outbox_events GROUP BY event_type, status;"

   # Cek transaksi PENDING / PENDING_AMBIGUOUS yang menunggu callback/rekonsiliasi
   docker compose exec postgres psql -U aggregator -d payment_aggregator -c \
     "SELECT vendor_code, status, COUNT(*) FROM transaction.inbound WHERE status IN ('PENDING', 'PENDING_AMBIGUOUS') GROUP BY vendor_code, status;"
   ```

3. **Monitoring Proses `worker`**:
   ```bash
   # Pantau log worker (outbox relay, reconciliation, error delivery)
   docker compose logs -f worker
   ```
   > **Catatan:** Saat ini `worker` belum mengekspos port `/metrics` Prometheus tersendiri (baru `api` di `:8080/metrics`). Jika diperlukan untuk alerting Prometheus, tambahkan HTTP server internal (mis. `:8081/metrics`) pada `cmd/worker/main.go` serta `prometheus-nats-exporter` di `docker-compose.yml`.

---

## 3. Profiling Performa dengan Go `pprof`

Server `pprof` berjalan terpisah pada port `6060` (di Docker Compose dipetakan ke `localhost:6060`; di production pastikan hanya di-bind ke `127.0.0.1:6060` atau jaringan internal).

```bash
# 1. Index pprof di browser
# http://localhost:6060/debug/pprof/

# 2. CPU Profiling selama 30 detik (membuka UI flamegraph di :8081)
go tool pprof -http=:8081 "http://127.0.0.1:6060/debug/pprof/profile?seconds=30"

# 3. Heap / Total Alokasi Memori (melacak beban GC)
go tool pprof -alloc_space -http=:8082 "http://127.0.0.1:6060/debug/pprof/heap"

# 4. Heap / Memori Aktif Tertahan (mendeteksi memory leak)
go tool pprof -inuse_space -http=:8083 "http://127.0.0.1:6060/debug/pprof/heap"

# 5. Cek Goroutine & Mutex Contention
curl http://127.0.0.1:6060/debug/pprof/goroutine?debug=1
curl http://127.0.0.1:6060/debug/pprof/mutex?debug=1
```

---

## 4. Akses Logs & Database

### Melihat Structured Logs (JSON)
```bash
# Gabungan API & Worker
make logs

# Filter per service
docker compose logs -f api
docker compose logs -f worker
```
Setiap log API menyertakan `request_id`, `correlation_id`, `merchant_id`, `method`, `path`, `status_code`, dan `latency_ms`.

### Akses PostgreSQL & Redis via Docker
```bash
# Masuk ke psql (langsung ke PostgreSQL)
docker compose exec postgres psql -U aggregator -d payment_aggregator

# Cek partisi & index
docker compose exec postgres psql -U aggregator -d payment_aggregator -c "\d+ transactions"

# Masuk ke Redis CLI
docker compose exec redis redis-cli
```

---

## 5. Cara Akses API (Auth, HMAC, Idempotency & Admin)

Untuk merchant, berikan [Panduan Integrasi Merchant](docs/merchant-integration.md): alur, endpoint, callback, error, dan contoh kode.

### A. Public Merchant API (`/v1/payments/*`, `/v1/reports/*`)
Wajib menyertakan header autentikasi berikut:
- `X-API-Key`: API key merchant
- `X-Timestamp`: Unix epoch detik (toleransi skew ±300 detik)
- `X-Nonce`: UUID unik per request (anti-replay)
- `X-Signature`: Hex lowercase `HMAC-SHA256(secret, canonical)`
- `Idempotency-Key`: Wajib untuk semua request `POST`

Formula *canonical string*:
```text
METHOD + ":" + PATH + ":" + X-Timestamp + ":" + X-Nonce + ":" + LOWERCASE_HEX(SHA256(RAW_BODY))
```
*(Untuk `GET` dengan body kosong, gunakan SHA-256 string kosong: `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`.)*

### B. Vendor Endpoints (`/v1/<vendor>/...`)
Setiap provider mendeklarasikan endpoint sendiri di `internal/adapter/provider/<nama>/http.go`.
- `POST /v1/xendit/webhook` → diverifikasi melalui header `x-callback-token`.
- `POST /v1/doku/webhook` → diverifikasi melalui header `Client-Id`, `Request-Id`, `Request-Timestamp`, dan `Signature`. Path ini juga bagian dari perhitungan signature, jadi jangan diubah.

> **Perubahan:** route generik `/v1/webhooks/:vendor` sudah dihapus. Callback di dashboard Xendit dan DOKU harus diperbarui ke URL di atas.

### C. Internal Ops / Circuit Breaker Control (`/v1/:vendor/circuit`)
Hanya dapat diakses dari CIDR yang terdaftar di `INTERNAL_ALLOW_CIDRS` dengan header `X-Admin-Role: ADMIN`:
```bash
# Contoh memaksa Circuit Breaker DOKU terbuka (failover/incident)
curl -X POST http://localhost:8080/v1/doku/circuit \
  -H "Content-Type: application/json" \
  -H "X-Admin-Role: ADMIN" \
  -d '{"action":"FORCE_OPEN"}'
```

---

## 6. Testing & Load Testing

```bash
# Build seluruh binary
make build

# Jalankan unit test dengan race detector
make test

# Jalankan integration test (membutuhkan Docker untuk Testcontainers)
make test-integration

# Jalankan load test k6 (profil loadtest)
make loadtest
```

### Mock DOKU QRIS (tanpa kredensial DOKU)
`make up-mock` menjalankan stack dengan vendor `DOKU_QRIS` yang diarahkan ke mock lokal (`cmd/mock-doku`, `localhost:8090`). Data mock hilang saat container restart. `{ref}` adalah ID transaksi aggregator.

```bash
# Simulasikan pelanggan membayar atau gagal membayar
curl -X POST localhost:8090/__mock/qris/{ref}/pay
curl -X POST localhost:8090/__mock/qris/{ref}/fail
curl localhost:8090/__mock/qris/{ref}

# Dua panggilan generate berikutnya dijawab 500
curl -X POST localhost:8090/__mock/scenarios -d '{"operation":"generate","httpStatus":500,"caseCode":"01","responseMessage":"Internal Server Error","times":2}'
# Timeout: DOKU tetap memproses, tetapi jawabannya terlambat 10 detik
curl -X POST localhost:8090/__mock/scenarios -d '{"operation":"generate","delayMs":10000}'
curl -X DELETE localhost:8090/__mock/scenarios
```

Mock menolak request yang tidak memuat semua field wajib di dokumentasi DOKU.

**Simulator QRIS.** Ada dua tampilan untuk mensimulasikan pelanggan yang membayar:
- Di dashboard: menu **Simulator QRIS** (`http://localhost:8080/dashboard`, setelah login). Isi URL mock dengan `http://127.0.0.1:8090` lalu klik **Simpan URL**. Browser memanggil mock langsung, jadi mock harus mengizinkan origin dashboard lewat `MOCK_DOKU_CORS_ORIGINS` (default `http://localhost:8080,http://127.0.0.1:8080`). Ubah nilainya jika `API_HOST_PORT` bukan 8080.
- Mandiri, tanpa dashboard: `http://127.0.0.1:8090/__mock/simulator`.

Keduanya menampilkan daftar QRIS, QR-nya, dan tombol **Bayar** atau **Gagal**. Mock hanya mengubah status di sisi DOKU. Aggregator mengetahui perubahan itu saat worker melakukan reconciliation, lalu worker mengirim callback ke merchant. Tunggu sampai reconciliation berjalan.

### Cek Memory Leak, Latency & Spike

```bash
make perf                    # spike test, sekitar 3-4 menit (run pertama lebih lama)
make perf-soak MINUTES=30    # beban konstan, untuk memburu leak yang lambat
```

Keduanya menjalankan [test/perf/perf_check.sh](test/perf/perf_check.sh): stack sementara dengan mock DOKU di network Docker tanpa port host dan tanpa internet, sehingga database dan container development tidak tersentuh. Yang dibutuhkan hanya Docker, `jq`, dan `openssl`.

Urutannya: pemanasan, baseline, beban, snapshot, siklus beban kedua, snapshot akhir. Hasilnya tabel PASS / WARN / FAIL, dan exit code 1 jika ada FAIL. Cara membaca heap dan goroutine:

- **FAIL:** naik lagi di siklus kedua, indikasi leak.
- **WARN:** naik lalu berhenti, biasanya pool atau buffer. Pastikan dengan `make perf-soak`.

Opsi lewat environment: `PEAK_VUS=300` (puncak VU, bawaan 150), `KEEP=1` (simpan profil pprof di `/tmp/perf-check/`), `SKIP_RACE=1` (lewati `go test -race`). Cache Go disimpan di volume `pa-perf-gocache`; hapus dengan `docker volume rm pa-perf-gocache`.

Di Claude Code, jalankan `/perf-check`.

---

## 7. Simulasi Spesifikasi Server (CPU, RAM & Perbandingan Benchmark)

`docker-compose.yml` sudah dikonfigurasi dengan batas resource yang terparameterisasi (`cpus`, `mem_limit`, `memswap_limit` untuk menonaktifkan swap, `ulimits.nofile=65536`, `GOMEMLIMIT`, dan `GOMAXPROCS`), serta rotasi log (`50m` x 3 file).

### Default Simulasi Server
- **`api`**: `2.0` vCPU, `2 GB` RAM (`GOMEMLIMIT=1600MiB`, `GOMAXPROCS=2`)
- **`worker`**: `1.0` vCPU, `1 GB` RAM (`GOMEMLIMIT=800MiB`, `GOMAXPROCS=1`)
- **`postgres`**: `2.0` vCPU, `2 GB` RAM (`shm_size=512mb`, `shared_buffers=512MB`, `max_connections=300`)
- **`pgbouncer`**: `1.0` vCPU, `256 MB` RAM (`MAX_CLIENT_CONN=2000`, `DEFAULT_POOL_SIZE=50`)
- **`redis` / `nats`**: masing-masing `1.0` vCPU, `512 MB` RAM

### Cara Mengubah Spek untuk Perbandingan Benchmark
Anda bisa mengganti spesifikasi langsung via environment variable tanpa mengedit `docker-compose.yml`:

```bash
# Skenario A: Server Kecil (1 vCPU / 1 GB RAM)
API_CPUS=1.0 API_GOMAXPROCS=1 API_MEM_LIMIT=1g API_GOMEMLIMIT=800MiB docker compose up -d

# Skenario B: Server Menengah (4 vCPU / 4 GB RAM)
API_CPUS=4.0 API_GOMAXPROCS=4 API_MEM_LIMIT=4g API_GOMEMLIMIT=3200MiB docker compose up -d

# Pantau penggunaan CPU, RAM, & Network I/O realtime saat benchmark
docker stats
```

---

## 8. Konfigurasi & Menambah Vendor Baru

Pengaturan non-rahasia ada di **`.config.toml`**. Rahasia dan nilai per-deployment dibaca dari environment dengan sintaks `${NAME}` atau `${NAME:-default}`, sehingga secret tidak pernah ditulis di file.

- Lokasi file: `.config.toml` di working directory, atau path di `CONFIG_FILE`.
- Aplikasi **gagal start** jika vendor yang aktif kekurangan kredensial, atau jika database/AES key tidak valid. Tidak ada vendor yang setengah aktif.
- Vendor yang aktif ditentukan oleh `[vendors] enabled`. `default` dipakai jika merchant tidak mengirim `preferred_vendor` yang valid.

### Menambah vendor
Routing admin (`/v1/:vendor/circuit`) dan `preferred_vendor` bersifat generik, jadi cukup:

1. Buat `internal/adapter/provider/<nama>/module.go` yang memanggil `vendor.RegisterBuilder("<nama>", build)` di `init()`. Isi `Built.Routes` jika vendor punya endpoint.
2. Buat `internal/adapter/provider/<nama>/http.go` untuk mendeklarasikan endpoint (mount otomatis di `/v1/<nama>/...`).
3. Tambahkan blank import di `internal/adapter/provider/all/all.go`.
4. Tambahkan section `[vendors.<nama>]` di `.config.toml` dan masukkan ke `[vendors] enabled`.
5. Tambahkan dokumentasi endpoint baru di `openapi.yaml` jika perlu.

Lihat `internal/adapter/provider/xendit/` sebagai contoh.
