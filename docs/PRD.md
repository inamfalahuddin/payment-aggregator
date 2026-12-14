# PRD: Payment Gateway Aggregator

- **Status:** Draf v1.0
- **Tanggal:** 2026-12-14
- **Dokumen terkait:** [README](../README.md), [Spec callback merchant](../specs/001-merchant-callback-notify/spec.md), [Desain settlement H+1](superpowers/specs/2026-12-07-settlement-h1-design.md), [Rencana broker viewer](superpowers/plans/2026-12-10-broker-message-viewer.md)

> Written for: tim produk, engineering, dan operator. PRD ini merangkum kondisi sistem yang ada di repo serta kebutuhan yang sedang atau akan dikerjakan. Bagian yang belum diimplementasikan ditandai jelas.

---

## 1. Ringkasan

Payment Gateway Aggregator adalah layanan middleware yang menerima permintaan pembayaran dari merchant melalui satu API, lalu meneruskannya ke vendor pembayaran (saat ini Xendit, DOKU, Midtrans, dan Manjo). Layanan ini juga mencatat status transaksi, menerima webhook dari vendor, menyediakan laporan, dan memberi operator dashboard untuk memantau serta mengendalikan transaksi.

**Masalah yang diselesaikan**
- Merchant cukup terintegrasi dengan satu API, tidak perlu menulis integrasi terpisah untuk tiap vendor.
- Operator bisa mengalihkan trafik antar vendor (routing dan circuit breaker) saat ada insiden.
- Status pembayaran dan settlement tercatat konsisten, dapat diaudit, dan bisa direkonsiliasi.

**Pengguna**

| Peran | Kode di sistem | Kebutuhan utama |
|---|---|---|
| Merchant developer | `MERCHANT_DEV` | Membuat, membatalkan, dan merefund pembayaran; melihat laporan; menerima callback |
| Admin operator | `ADMIN` | Memantau transaksi, mengelola channel, membatalkan/merefund, memicu notify, membuka log |
| Finance | `FINANCE` | Melihat ringkasan, laporan, dan settlement |

---

## 2. Tujuan dan Non-Tujuan

### Tujuan
1. Satu API untuk pembayaran lintas vendor dengan keamanan berlapis (API key, HMAC, anti-replay, idempotency).
2. Status transaksi akurat walaupun vendor timeout (status `PENDING_AMBIGUOUS` lalu rekonsiliasi).
3. Throughput tinggi dengan batas konkurensi per vendor dan resource yang bisa diatur.
4. Operator bisa bertindak tanpa bantuan engineering (notify ulang, cancel, refund, ubah routing).
5. Observability: log terstruktur, metrik Prometheus, pprof, dan NATS monitoring.

### Non-tujuan (saat ini)
- Tidak menyediakan UI checkout untuk end-user (belum ada di repo).
- Tidak mengelola KYC atau onboarding merchant (belum ada di repo).
- Kebijakan penyimpanan data kartu belum didokumentasikan; perlu dipastikan sebelum PRD ini final.
- Settlement dan disbursement otomatis belum berjalan (lihat bagian 6).

---

## 3. Arsitektur Singkat

| Komponen | Teknologi | Peran |
|---|---|---|
| API server (`cmd/api`) | Go, Fiber v2 | Endpoint merchant `/v1/payments`, `/v1/reports`, webhook vendor, admin `/v1/admin`, dashboard `/dashboard` |
| Worker (`cmd/worker`) | Go | Outbox relay, rekonsiliasi, pengiriman callback merchant, job settlement (rencana) |
| Database | PostgreSQL 16 via PgBouncer | Sumber kebenaran: schema `transaction`, `merchants`, `summary`, `vendor_*`, `outbox_events` |
| Cache / lock | Redis | Lock idempotency dan nonce anti-replay |
| Event bus | NATS JetStream (stream `PAYMENTS`) | Event status transaksi dan outbox |
| Konfigurasi | `.config.toml` + environment | Non-rahasia di file, rahasia dari env `${NAME}` |

**Prinsip desain**
- Vendor ditambahkan sebagai modul terpisah di `internal/adapter/provider/<nama>` tanpa mengubah routing generik.
- Aplikasi gagal start bila vendor yang aktif kekurangan kredensial (tidak ada vendor setengah aktif).
- Event disimpan di outbox dalam transaksi yang sama dengan perubahan status, lalu dikirim ke NATS oleh worker.

---

## 4. Fitur yang Sudah Ada

### 4.1 Pembayaran merchant
- `POST /v1/payments`: buat pembayaran (wajib `Idempotency-Key`).
- `GET /v1/payments` dan `GET /v1/payments/:id`: daftar dan detail.
- `POST /v1/payments/:id/cancel`: batalkan.
- `POST /v1/payments/:id/refunds`: refund (penuh atau sebagian).
- Pemilihan vendor: `preferred_vendor` dari merchant, dengan `vendors.default` sebagai cadangan bila nilainya tidak valid.
- Channel pembayaran dikelola lewat admin (`/v1/admin/channels`), termasuk routing per channel.

### 4.2 Autentikasi dan keamanan
- Header merchant: `X-API-Key`, `X-Timestamp` (toleransi ±300 detik), `X-Nonce` (anti-replay), `X-Signature` (HMAC-SHA256 atas method, path, timestamp, nonce, dan SHA-256 body).
- Webhook vendor diverifikasi dengan mekanisme masing-masing (token untuk Xendit; signature dan header `Client-Id`/`Request-Id` untuk DOKU).
- Kontrol internal (`/v1/:vendor/circuit`, `/v1/admin/*`) dibatasi per CIDR internal dan header role.
- Data sensitif dienkripsi dengan AES (kunci master 32 byte dari env).
- Proteksi SSRF pada alamat tujuan yang dimasukkan merchant.

### 4.3 Dashboard admin (`/dashboard`)
- Login dengan username dan password dari konfigurasi, sesi berlaku `session_ttl` (default 8 jam).
- Halaman: ringkasan transaksi, daftar transaksi (inbound dan outbound), detail dengan riwayat panggilan vendor, merchant, channel, kesehatan vendor, log, dan monitoring.
- Aksi: cancel, refund, ubah routing dan channel, membuka circuit vendor.

### 4.4 Vendor
| Vendor | Kode | Status |
|---|---|---|
| Xendit | `xendit` | Aktif (default) |
| DOKU (non-SNAP) | `doku` | Aktif |
| DOKU SNAP QRIS | `doku_qris` | Menunggu kredensial sandbox dan kunci RSA merchant |
| Midtrans | `midtrans` | Aktif |
| Manjo | `manjo` | Aktif (UAT) |

- Setiap vendor punya batas `max_concurrent` dan `worker_max_concurrent`, serta circuit breaker.
- Panggilan vendor dicatat di `vendor_*.logs_transaction` dan callback di `logs_callback`.

### 4.5 Laporan
- `GET /v1/reports/monthly` dan `GET /v1/reports/quarterly`.
- Materialized view ringkasan bulanan (`summary.mv_monthly_settlement`).

### 4.6 Keandalan
- Circuit breaker, bulkhead, dan retry per vendor.
- Outbox pattern untuk event status.
- Rekonsiliasi transaksi `PENDING` dan `PENDING_AMBIGUOUS` oleh worker.
- Health probe: `/healthz` (liveness), `/readyz` (cek PostgreSQL, Redis, NATS).

### 4.7 Observabilitas
- Log JSON dengan `request_id`, `correlation_id`, `merchant_id`, `latency_ms`.
- Metrik: `aggregator_http_requests_total`, `aggregator_http_request_duration_seconds`, `aggregator_vendor_call_duration_seconds`, `aggregator_circuit_breaker_state`.
- pprof di port 6060 (hanya loopback).
- Dokumentasi API interaktif: `/docs` (OpenAPI 3.0.3).

---

## 5. Fitur dalam Pengerjaan

### 5.1 Callback merchant otomatis dan manual (spec `001-merchant-callback-notify`, status Draft)

**Masalah:** Sampai saat ini merchant tidak menerima notifikasi otomatis, dan operator tidak bisa mengirim ulang callback saat sistem merchant sedang bermasalah.

**Kebutuhan utama**
- Setiap transaksi inbound dan outbound menyimpan alamat callback. Nilai diambil dari request (jika ada) atau default merchant, dan tidak berubah saat default diganti.
- Pengiriman otomatis saat status final tercapai (SUCCESS, FAILED, EXPIRED, CANCELLED, REFUNDED, PARTIALLY_REFUNDED untuk inbound; SUCCESS dan FAILED untuk outbound), dengan retry bertahap sampai 6 percobaan dalam sekitar 24 jam.
- Tombol **Notify** di dashboard: konfirmasi, hasil langsung terlihat, dan mencegah pengiriman ganda.
- Riwayat percobaan per transaksi (waktu, alamat, jenis pemicu, operator, hasil, kode respons).
- Semua notifikasi ditandatangani dengan signing secret merchant dan memuat ID notifikasi yang stabil.
- Keamanan: HTTPS wajib (HTTP hanya di development), tanpa redirect, timeout per percobaan, tolak alamat privat atau loopback.

**Metrik keberhasilan:** 100% percobaan tercatat; nol notifikasi ganda dari satu tekan atau tekan bersamaan; operator bisa mengirim ulang dalam 30 detik.

### 5.2 Penampil pesan broker dan error outbox (rencana, belum dikerjakan)
- Operator bisa membuka isi pesan di stream NATS `PAYMENTS` per sequence (baca saja, tanpa consumer baru).
- Error relay outbox disimpan di `outbox_events.last_error` dan `last_attempt_at`, lalu ditampilkan di dashboard halaman `#/events` dengan dua tab: "Pesan stream" dan "Outbox".
- Batas: payload dipotong 64 KiB, error 1000 karakter, paging maksimum 100 item.
- Hanya role ADMIN dan IP internal yang bisa mengaksesnya, karena payload berisi data pembayaran.

---

## 6. Fitur yang Direncanakan

### 6.1 Settlement H+1 dan disbursement (desain, model data sudah ada, job belum dibuat)
- Job harian di worker sekitar pukul 01:00 WIB memproses transaksi H-1 per merchant per vendor.
- Settlement dibentuk dalam satu transaksi database dengan `UNIQUE (type, merchant_id, vendor_code, period_date)` sehingga job yang diulang aman.
- Disbursement ke rekening merchant lewat API XENDIT dengan `external_id` yang stabil. Timeout menghasilkan `PENDING_AMBIGUOUS`, lalu direkonsiliasi.
- Saldo tercatat di `merchants.balances` (tidak boleh negatif) dan riwayatnya di `summary.balance_ledger`.
- **Terbuka:** mekanisme refund setelah settlement sudah cair, dan sumber rekening merchant untuk disbursement.

### 6.2 Metrik worker
- Worker mengekspos `/metrics` sendiri (saat ini hanya API).

---

## 7. Persyaratan Non-Fungsional

| Area | Target / Keterangan |
|---|---|
| Throughput | Dioptimasi untuk trafik tinggi. Batas konkurensi per vendor dikonfigurasi di `.config.toml`. Angka target belum ditetapkan secara formal. |
| Latensi API | Dipantau lewat `aggregator_http_request_duration_seconds` (p95 per path). Target angka belum didokumentasikan. |
| Ketersediaan | Probe liveness dan readiness; graceful shutdown dengan `shutdown_timeout` (default 25 detik). |
| Konsistensi | Idempotency untuk semua POST; outbox untuk event; status ambigu direkonsiliasi. |
| Keamanan | HMAC + anti-replay, enkripsi AES, pembatasan CIDR internal, SSRF guard, RBAC. |
| Resource | API 2 vCPU / 2 GB, worker 1 vCPU / 1 GB, PostgreSQL 2 vCPU / 2 GB (default `docker-compose`). |
| Audit | Riwayat status settlement dan ledger saldo; log panggilan vendor dan callback. |
| Retensi | Riwayat notifikasi disimpan minimal selama transaksi itu sendiri. Kebijakan retensi log belum didefinisikan. |

---

## 8. Alur Utama

**A. Pembayaran**
1. Merchant mengirim `POST /v1/payments` dengan header auth dan `Idempotency-Key`.
2. API memvalidasi, memilih vendor (`preferred_vendor` atau default), dan menyimpan transaksi `PENDING`.
3. API memanggil vendor. Bila timeout atau ambigu, status menjadi `PENDING_AMBIGUOUS`.
4. Vendor mengirim webhook ke `/v1/<vendor>/webhook`. Status diperbarui dan event masuk outbox.
5. Worker mengirim event ke NATS dan (fitur 5.1) ke callback merchant.
6. Merchant mengambil status lewat `GET /v1/payments/:id` bila perlu.

**B. Refund dan pembatalan**
1. Merchant atau admin memanggil `/cancel` atau `/refunds`.
2. Status berubah ke `CANCELLED`, `REFUNDED`, atau `PARTIALLY_REFUNDED`.
3. Event dikirim dan callback dipicu.

**C. Insiden vendor**
1. Operator melihat `GET /v1/admin/vendors/health` atau circuit di dashboard.
2. Operator memaksa circuit terbuka (`FORCE_OPEN`) untuk mengalihkan trafik.
3. Setelah pulih, circuit dikembalikan ke mode normal.

---

## 9. Kebutuhan Data

Tabel utama:

| Schema | Tabel | Isi |
|---|---|---|
| `transaction` | `inbound` | Pembayaran masuk, termasuk kolom settlement (sedang diperluas) |
| `transaction` | `outbound` | Settlement dan disbursement (rencana, sudah ada modelnya) |
| `merchants` | `accounts`, `balances`, `payment_networks` | Akun merchant, saldo, dan vendor yang dipakai |
| `summary` | `settle_histories`, `balance_ledger`, `mv_monthly_settlement` | Riwayat dan ringkasan |
| `vendor_*` | `logs_transaction`, `logs_callback` | Log panggilan vendor |
| `public` | `outbox_events`, `idempotency`, `channels`, `vendors` | Outbox, idempotency, konfigurasi |

Migrasi terakhir yang ada di repo adalah `000013_merchant_callbacks`. Rencana `000014_outbox_errors` harus menunggu `000013` masuk `main` (lihat catatan di rencana broker viewer).

---

## 10. Metrik Keberhasilan

| Metrik | Target |
|---|---|
| Transaksi dengan alamat callback (jika merchant punya default atau mengirim sendiri) | 100% (SC-001 callback) |
| Waktu operator mengirim ulang callback | < 30 detik |
| Notifikasi ganda dari satu aksi | 0 |
| Tiket "tolong kirim ulang callback" ke engineering | Turun ke 0 setelah rilis |
| Persentase transaksi yang berakhir `PENDING_AMBIGUOUS` lebih dari batas rekonsiliasi | Belum ditetapkan |
| Error rate API per vendor | Belum ditetapkan (dipantau lewat metrik) |

---

## 11. Risiko dan Mitigasi

| Risiko | Dampak | Mitigasi |
|---|---|---|
| Vendor timeout atau ambigu | Status tidak pasti, dana bisa tertahan | `PENDING_AMBIGUOUS`, rekonsiliasi, `external_id` stabil |
| Merchant menerima notifikasi berulang | Pemrosesan ganda di sisi merchant | ID notifikasi stabil, status terkini, dokumentasi de-duplikasi |
| Alamat callback mengarah ke jaringan internal (SSRF) | Akses ke layanan internal | Validasi saat buat dan saat kirim, blokir IP privat, tanpa redirect |
| Job settlement gagal di tengah | Settlement setengah jadi | Transaksi database, constraint unik, eksekusi ulang aman |
| Refund setelah settlement | Selisih saldo | Mekanisme belum final; perlu keputusan (lihat 12) |
| Secret bocor di repo | Akses tidak sah | Secret hanya dari env; `.config.toml` tidak berisi nilai rahasia |
| Dashboard login memakai kredensial default | Akses admin tidak sah | Wajib mengganti `username`/`password` di deployment |

---

## 12. Pertanyaan Terbuka

1. **Refund setelah settlement cair:** baris outbound terpisah atau nilai negatif? (desain settlement, bagian 6)
2. **Rekening merchant untuk disbursement:** dari mana sumbernya dan siapa yang mengelola? (desain settlement, pertanyaan nomor 2)
3. **Dokumentasi XENDIT disbursement:** endpoint, field, dan kode bank belum diverifikasi.
4. **Role FINANCE vs ADMIN:** batas akses fitur Notify dan settlement belum final di dashboard.
5. **Kebijakan retensi:** berapa lama log panggilan vendor dan riwayat notifikasi disimpan?
6. **Target SLO:** latensi, error rate, dan throughput belum ditetapkan.
7. **DOKU SNAP QRIS:** kapan kredensial sandbox dan kunci RSA merchant tersedia?

---

## 13. Milestone yang Diusulkan

| Fase | Isi | Status |
|---|---|---|
| M1 | Pembayaran, refund, cancel, webhook, HMAC, idempotency, dashboard dasar | Sudah ada |
| M2 | Routing multi-vendor, circuit breaker, outbox, rekonsiliasi, laporan | Sudah ada |
| M3 | Callback merchant otomatis dan manual (spec 001) | Dalam pengerjaan (Draft) |
| M4 | Penampil broker dan error outbox | Rencana |
| M5 | Settlement H+1 dan disbursement XENDIT | Desain, model data sebagian ada |
| M6 | Metrik worker, dokumentasi untuk merchant, hardening SLO | Belum dimulai |

---

## 14. Lampiran

- Endpoint lengkap: `http://localhost:8080/docs` (OpenAPI) atau [openapi.yaml](../internal/docs/) di repo.
- Prosedur menjalankan: [README](../README.md).
- Prinsip konstitusi proyek: [.specify/memory/constitution.md](../.specify/memory/constitution.md) masih berupa template kosong dan belum diisi.
