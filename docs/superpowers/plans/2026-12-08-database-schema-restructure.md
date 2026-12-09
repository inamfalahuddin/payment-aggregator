# Restrukturisasi Schema Database Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Memisahkan data ke dalam schema per fungsi: satu schema per vendor (log transaksi, log callback, daftar beneficiary), schema `transaction` untuk inbound/outbound, schema `merchants` untuk akun dan saldo, dan schema `summary` untuk riwayat settlement dan mutasi saldo.

**Architecture:** Migrasi baru bertingkat (`000008` dst.) yang memindahkan dan mengganti nama objek yang sudah ada, tanpa mengubah data. Repository Go diarahkan ke nama schema baru. Log per vendor memakai pola yang sudah ada (`VendorCallLogRepository.EnsureSchema`), lalu diperluas. Tabel `transaction.inbound` menjadi sumber kebenaran pembayaran, dan mirror trigger `inbound_entity` dihapus.

**Tech Stack:** PostgreSQL 16 (partisi, trigger, schema), Go (`pgx/v5`), `golang-migrate` (berkas `NNNNNN_nama.up.sql` / `.down.sql`), tes integrasi dengan tag `integration` dan `TEST_DATABASE_DSN`.

**Spec:** `docs/superpowers/specs/2026-12-07-settlement-h1-design.md` (draf). Rencana ini mengubah model data pada bagian 4 spec tersebut: `inbound_entity` diganti `transaction.inbound`. Spec perlu diperbarui pada Task 8.

## Global Constraints

- Nama schema vendor memakai prefix `vendor_` + kode vendor huruf kecil: `vendor_xendit`, `vendor_doku`, `vendor_midtrans`, `vendor_manjo`. Prefix `pg_` tidak bisa dipakai karena PostgreSQL menyimpannya untuk schema sistem. Kode di tabel `vendors` tetap huruf besar.
- Nama tabel log per vendor persis: `logs_transaction`, `logs_callback`, `logs_beneficiary`.
- Nama schema persis: `transaction`, `merchants`, `summary`.
- Setiap migrasi punya pasangan `.down.sql` yang mengembalikan keadaan sebelumnya.
- Setiap migrasi idempoten (`IF NOT EXISTS`, `IF EXISTS`) sehingga aman dijalankan ulang.
- Tidak ada data yang dihapus. Perpindahan memakai `ALTER ... SET SCHEMA` atau `RENAME`.
- Nominal selalu `BIGINT` dalam satuan terkecil (rupiah), tidak pernah `FLOAT`.
- Nomor rekening dan nomor HP disimpan sebagai `VARCHAR`, tidak pernah integer, agar leading zero tidak hilang.

## Review Focus

- Kode vendor tidak valid atau huruf kecil (`manjo` vs `MANJO`) masuk ke nama schema → harus ditolak sebelum SQL (sudah ada di `vendorSchema`, perlu diuji untuk tiga vendor baru). Tes di Task 2.
- Nomor rekening dengan leading zero (`0012345`) → tersimpan utuh dan cocok saat dicari ulang. Tes di Task 4.
- Nomor HP e-wallet dalam bentuk `08...` dan `+628...` → dinormalisasi ke satu bentuk sebelum disimpan, agar satu beneficiary tidak tersimpan dua kali. Tes di Task 4.
- Callback berisi body bukan JSON atau kosong → tetap tersimpan di `logs_callback` dengan `error_message`, dan tidak membuat request gagal dengan panik. Tes di Task 3.
- Callback yang sama dikirim ulang vendor → tercatat dua kali (dua baris, satu per penerimaan), tidak membuat pembayaran diproses dua kali. Tes di Task 3.
- Migrasi dijalankan dua kali → tidak error dan tidak menduplikasi data. Tes di Task 9.
- Saldo tidak boleh negatif → `CHECK (>= 0)` pada `merchants.balances`. Tes di Task 6.

## File Structure

- Create: `migrations/000008_vendor_schemas.up.sql` / `.down.sql`: schema vendor dan rename `transaction_logs` → `logs_transaction`.
- Create: `migrations/000009_transaction_schema.up.sql` / `.down.sql`: pindahkan `transactions` ke `transaction.inbound`, rename `outbound_entity` → `outbound`, hapus mirror.
- Create: `migrations/000010_merchants_schema.up.sql` / `.down.sql`: schema `merchants` (accounts, balances, payment_networks).
- Create: `migrations/000011_summary_schema.up.sql` / `.down.sql`: schema `summary` (settle_histories, balance_ledger, monthly_settlement).
- Modify: `internal/repository/postgres/vendor_call_log_repo.go`: nama tabel baru, dan `EnsureSchema` membuat `logs_callback` dan `logs_beneficiary`.
- Create: `internal/repository/postgres/vendor_callback_repo.go`: menulis `logs_callback`.
- Create: `internal/repository/postgres/beneficiary_repo.go`: membaca dan menulis `logs_beneficiary`.
- Modify: `internal/domain/vendor_log.go`: tambah `VendorCallbackLog`, `Beneficiary`, `VendorCallbackLogger`, `BeneficiaryStore`.
- Modify: `internal/service/webhook_service.go`: catat setiap callback yang masuk.
- Modify: `internal/repository/postgres/payment_repo.go`, `report_repo.go`, `admin_query_repo.go`, `vendor_repo.go`, `merchant` repo: ganti nama tabel.
- Modify: `internal/service/reconciliation_service.go`: baca dari `transaction.inbound`.
- Modify: `test/integration/transaction_schema_test.go`, `vendor_call_log_test.go`, `vendor_schema_test.go`, `channel_repo_test.go`: sesuaikan nama schema dan tabel.
- Modify: `docker-compose.yml`: tambahkan migrasi baru ke `docker-entrypoint-initdb.d`. Saat ini hanya `000004` yang dipasang secara eksplisit (baris 42).
- Modify: `docs/superpowers/specs/2026-12-07-settlement-h1-design.md`: perbarui bagian 4.

---

### Task 1: Baseline dan database uji

**Files:**
- Test: `test/integration/schema_baseline_test.go` (baru)

**Interfaces:**
- Consumes: `TEST_DATABASE_DSN`
- Produces: helper `ledgerPool(t)` yang sudah ada, dipakai oleh semua tes schema berikutnya.

- [ ] **Step 1: Catat keadaan awal.** Jalankan `go test -tags integration ./test/integration/...` dengan `TEST_DATABASE_DSN` ke database yang sudah dimigrasi sampai `000007`. Simpan hasilnya sebagai baseline.
- [ ] **Step 2: Tulis tes yang memastikan keadaan sekarang**, yaitu `public.transactions`, `transaction.inbound_entity`, `transaction.outbound_entity`, `public.merchants` ada. Tes ini akan dibalik pada Task 5 dan 6.
- [ ] **Step 3: Jalankan tes baseline** dan pastikan hijau.
- [ ] **Step 4: Commit** `test: record schema baseline before restructure`

---

### Task 2: Schema per vendor dengan tiga tabel log

**Files:**
- Create: `migrations/000008_vendor_schemas.up.sql`, `.down.sql`
- Modify: `internal/repository/postgres/vendor_call_log_repo.go`
- Test: `test/integration/vendor_call_log_test.go`

**Interfaces:**
- Consumes: `vendorSchema(code string) (string, error)` yang sudah ada.
- Produces: `EnsureSchema(ctx, vendorCode string) error` membuat schema dan tiga tabel: `logs_transaction`, `logs_callback`, `logs_beneficiary`. `LogVendorCall` menulis ke `logs_transaction`.

Daftar vendor dibuat di migrasi, dengan `CREATE SCHEMA IF NOT EXISTS` untuk `xendit`, `doku`, `midtrans`, dan `manjo`. Vendor baru tetap dibuat saat startup lewat `EnsureSchema`, sama seperti sekarang.

- [ ] **Step 1: Tulis tes.** Untuk setiap vendor (`XENDIT`, `DOKU`, `MIDTRANS`, `MANJO`), `EnsureSchema` lalu cek `to_regclass('<schema>.logs_transaction')`, `logs_callback`, dan `logs_beneficiary` tidak null. Tambahkan kasus negatif: kode `MANJO; DROP TABLE` ditolak dengan `domain.ErrValidation`.
- [ ] **Step 2: Jalankan tes, pastikan gagal** dengan "relation does not exist".
- [ ] **Step 3: Tulis migrasi `000008`.** Buat schema vendor. Untuk schema yang sudah punya `transaction_logs` (`xendit`, `doku`, `manjo` dari `EnsureSchema` sebelumnya), lakukan `ALTER TABLE ... RENAME TO logs_transaction` dengan guard `IF EXISTS`. Rename juga index yang berawalan `idx_<schema>_tl_`. Down: rename balik.
- [ ] **Step 4: Ubah `EnsureSchema`.** Ganti nama tabel dari `transaction_logs` ke `logs_transaction` di semua statement. Tambahkan `logs_callback` dan `logs_beneficiary` (kolom di Task 3 dan 4). Ubah `LogVendorCall` ke `logs_transaction`.
- [ ] **Step 5: Jalankan tes**, pastikan hijau.
- [ ] **Step 6: Commit** `feat(db): per-vendor schemas with logs_transaction table`

---

### Task 3: Log callback vendor (`logs_callback`)

**Files:**
- Modify: `internal/domain/vendor_log.go`: tambah `VendorCallbackLog` dan `VendorCallbackLogger`.
- Create: `internal/repository/postgres/vendor_callback_repo.go`
- Modify: `internal/service/webhook_service.go`
- Test: `test/integration/vendor_callback_test.go` (baru), `internal/service/webhook_service_test.go`

**Interfaces:**
- Consumes: `EnsureSchema` dari Task 2.
- Produces:
  ```go
  type VendorCallbackLog struct {
      TransactionID *uuid.UUID // nil jika transaksi tidak ditemukan
      OrderID       string
      Event         string // PAYMENT_SUCCESS, PAYMENT_FAILED, REFUND, ...
      Accepted      bool   // true jika callback diterima dan diproses
      HTTPStatus    int    // status yang dikembalikan ke vendor
      ErrorCode     string
      ErrorMessage  string
      RequestMethod, RequestURL string
      RequestHeaders, ResponseHeaders []HeaderPair
      RequestBody, ResponseBody []byte
      CurlCommand   string
      CreatedAt     time.Time
  }
  type VendorCallbackLogger interface {
      LogVendorCallback(ctx context.Context, vendorCode string, l VendorCallbackLog) error
  }
  ```

- [ ] **Step 1: Tulis tes integrasi.** Callback sukses dan callback dengan body bukan JSON keduanya tersimpan. Field `accepted`, `error_code`, `http_status` terisi sesuai. Kirim callback yang sama dua kali: keduanya tercatat, dua baris.
- [ ] **Step 2: Tulis tes unit** untuk `webhook_service`: callback yang gagal verifikasi signature tetap dicatat dengan `Accepted = false`.
- [ ] **Step 3: Jalankan tes, pastikan gagal.**
- [ ] **Step 4: Implementasi repository** dengan pola `headersJSON` dan nil-to-empty seperti `vendor_call_log_repo.go`. Tulis ke `<schema>.logs_callback`.
- [ ] **Step 5: Panggil logger dari `webhook_service`**, di setiap jalur (diterima, ditolak, error). Pakai `defer` untuk memastikan satu baris per callback. Logger error hanya di-log, tidak menggagalkan respons ke vendor.
- [ ] **Step 6: Jalankan tes**, pastikan hijau.
- [ ] **Step 7: Commit** `feat(vendor): record inbound callbacks in logs_callback`

---

### Task 4: Daftar beneficiary (`logs_beneficiary`)

**Files:**
- Modify: `internal/domain/vendor_log.go`: tambah `Beneficiary` dan `BeneficiaryStore`.
- Create: `internal/repository/postgres/beneficiary_repo.go`
- Test: `test/integration/beneficiary_repo_test.go` (baru)

**Interfaces:**
- Consumes: schema vendor dari Task 2.
- Produces:
  ```go
  type Beneficiary struct {
      Method       string // BANK_TRANSFER, EWALLET
      BankCode     string // kode bank, atau kode e-wallet
      AccountNo    string // nomor rekening; kosong untuk e-wallet
      PhoneNo      string // nomor HP dalam bentuk +62...; kosong untuk bank
      AccountName  string
      CheckedAt    time.Time
  }
  type BeneficiaryStore interface {
      Find(ctx context.Context, vendorCode string, b Beneficiary) (Beneficiary, bool, error)
      Upsert(ctx context.Context, vendorCode string, b Beneficiary) error
  }
  ```
  Kunci unik: `(method, bank_code, account_no, phone_no)`.

Tabel `logs_beneficiary` menyimpan hasil cek nama. Pencarian dilakukan di sini dulu, sehingga vendor tidak dipanggil ulang untuk rekening yang sudah dicek.

- [ ] **Step 1: Tulis tes.** `Upsert` lalu `Find` mengembalikan data yang sama. Nomor `0012345` tetap `0012345`. `08123456789` dan `+628123456789` menghasilkan satu baris (normalisasi ke `+62...`).
- [ ] **Step 2: Jalankan tes, pastikan gagal.**
- [ ] **Step 3: Implementasi** normalisasi nomor HP di `beneficiary_repo.go` (satu fungsi `normalizePhone`), lalu `Find` dan `Upsert` dengan `INSERT ... ON CONFLICT DO UPDATE SET account_name, checked_at`.
- [ ] **Step 4: Jalankan tes**, pastikan hijau.
- [ ] **Step 5: Commit** `feat(vendor): beneficiary store for account name lookups`

---

### Task 5: Schema `transaction` (`inbound` dan `outbound`)

**Files:**
- Create: `migrations/000009_transaction_schema.up.sql`, `.down.sql`
- Modify: `internal/repository/postgres/payment_repo.go` (6 referensi), `report_repo.go` (2), `admin_query_repo.go` (5), `vendor_repo.go` (1), `internal/service/reconciliation_service.go` (1), `internal/domain/admin_query.go`, `internal/handler/admin_query_handler.go`, `internal/service/admin_query.go`
- Test: `test/integration/transaction_schema_test.go`

**Interfaces:**
- Produces: `transaction.inbound` (semua pembayaran masuk, sumber kebenaran), `transaction.outbound` (settlement dan disbursement). Mirror `transaction.inbound_entity` dan trigger `trg_sync_inbound_entity` dihapus.

Langkah migrasi:
1. `CREATE SCHEMA IF NOT EXISTS transaction` (sudah ada di 000007).
2. `ALTER TABLE public.transactions SET SCHEMA transaction`, lalu `ALTER TABLE transaction.transactions RENAME TO inbound`. Partisi ikut dipindah. Verifikasi di database uji apakah partisi `transactions_2026_12`, `transactions_2027_01`, dan `transactions_default` ikut pindah dan berganti nama induknya. Jika tidak, pindahkan partisi satu per satu.
3. `ALTER TABLE transaction.outbound_entity RENAME TO outbound`.
4. Hapus trigger dan fungsi sync, lalu hapus `transaction.inbound_entity`. Kolom yang dipakai settlement (`settlement_date`, `net_amount`, `status`, `outbound_id`) dipindah ke `transaction.inbound` sebagai kolom turunan yang dihitung di query. Keputusan ada di pertanyaan terbuka nomor 1.
5. `mv_monthly_settlement` dipindah ke schema `summary` di Task 7.

- [ ] **Step 1: Tulis tes** yang memastikan `transaction.inbound` dan `transaction.outbound` ada, `public.transactions` tidak ada, dan `transaction.inbound_entity` tidak ada.
- [ ] **Step 2: Jalankan tes, pastikan gagal.**
- [ ] **Step 3: Tulis migrasi `000009`** sesuai langkah di atas, beserta `.down.sql` yang membalik semuanya.
- [ ] **Step 4: Ganti nama tabel di Go.** Cari `transactions`, `transaction.inbound_entity`, dan `transaction.outbound_entity` di `internal/`. Pakai `pgx.Identifier` atau nama qualified (`transaction.inbound`). Jalankan `go build ./...`.
- [ ] **Step 5: Jalankan tes integrasi** untuk Go dan SQL, pastikan hijau. Sesuaikan `transaction_schema_test.go` ke nama baru.
- [ ] **Step 6: Commit** `refactor(db): move payments to transaction.inbound and rename outbound`

---

### Task 6: Schema `merchants`

**Files:**
- Create: `migrations/000010_merchants_schema.up.sql`, `.down.sql`
- Modify: repository merchant di `internal/repository/postgres/` (cari `FROM merchants`), `internal/middleware/auth_hmac.go` bila memakai query langsung
- Test: `test/integration/merchants_schema_test.go` (baru)

**Interfaces:**
- Produces:
  - `merchants.accounts`: isi dari `public.merchants` (`id`, `name`, `api_key`, `hmac_secret_enc`, `webhook_url`, `webhook_secret_enc`, `status`, `created_at`, `updated_at`).
  - `merchants.balances`: `merchant_id VARCHAR(32) PK REFERENCES merchants.accounts(id)`, `currency CHAR(3)`, `active_balance BIGINT NOT NULL DEFAULT 0 CHECK (active_balance >= 0)`, `settle_balance BIGINT NOT NULL DEFAULT 0 CHECK (settle_balance >= 0)`, `updated_at`.
  - `merchants.payment_networks`: `merchant_id`, `vendor_code` (FK ke `public.vendors`), `channel_code` (FK ke `public.channels`, nullable), `enabled BOOLEAN`, PK `(merchant_id, vendor_code, channel_code)`.

Langkah: `ALTER TABLE public.merchants SET SCHEMA merchants` lalu `RENAME TO accounts`. Buat `balances` dan `payment_networks`. Backfill `balances` dengan satu baris 0 untuk setiap merchant yang sudah ada. Isi `payment_networks` dari `channel_vendors` jika merchant memakai routing; jika tidak, dibiarkan kosong (pertanyaan terbuka nomor 3).

- [ ] **Step 1: Tulis tes.** Setiap merchant punya baris `balances`. `active_balance = -1` ditolak `CHECK`. `payment_networks` menolak vendor yang tidak ada di `vendors`.
- [ ] **Step 2: Jalankan tes, pastikan gagal.**
- [ ] **Step 3: Tulis migrasi `000010`** dan `.down.sql`.
- [ ] **Step 4: Ganti nama tabel di Go** (`merchants` → `merchants.accounts`). Jalankan `go build ./...` dan tes.
- [ ] **Step 5: Jalankan tes**, pastikan hijau.
- [ ] **Step 6: Commit** `refactor(db): merchants schema with balances and payment networks`

---

### Task 7: Schema `summary`

**Files:**
- Create: `migrations/000011_summary_schema.up.sql`, `.down.sql`
- Create: `internal/repository/postgres/summary_repo.go`
- Test: `test/integration/summary_schema_test.go` (baru)

**Interfaces:**
- Produces:
  - `summary.settle_histories`: log setiap perubahan status settlement. Kolom: `id BIGSERIAL`, `outbound_id UUID REFERENCES transaction.outbound(id)`, `from_status`, `to_status`, `attempt`, `vendor_ref_id`, `last_error`, `created_at`.
  - `summary.balance_ledger`: setiap kredit atau debit saldo. Kolom: `id BIGSERIAL`, `merchant_id`, `direction` (`CREDIT`/`DEBIT`), `bucket` (`ACTIVE`/`SETTLE`), `amount BIGINT CHECK (amount > 0)`, `balance_after BIGINT`, `reference_type`, `reference_id`, `description`, `created_at`.
  - `summary.monthly_settlement`: materialized view `mv_monthly_settlement` yang dipindah dari public, dengan sumber `transaction.inbound`.

- [ ] **Step 1: Tulis tes.** Satu perubahan status settlement menghasilkan satu baris `settle_histories`. Kredit lalu debit menghasilkan dua baris `balance_ledger` dengan `balance_after` yang benar. `amount = 0` ditolak.
- [ ] **Step 2: Jalankan tes, pastikan gagal.**
- [ ] **Step 3: Tulis migrasi `000011`**: buat schema dan tabel, pindahkan MV dengan `ALTER MATERIALIZED VIEW ... SET SCHEMA summary`, lalu buat ulang indeks unik di MV.
- [ ] **Step 4: Implementasi `summary_repo.go`** dengan `AppendSettleHistory` dan `AppendBalanceEntry`. Keduanya dipanggil dari transaksi yang sama dengan perubahan status atau saldo, agar tidak ada perubahan tanpa log.
- [ ] **Step 5: Jalankan tes**, pastikan hijau.
- [ ] **Step 6: Commit** `feat(db): summary schema for settlement history and balance ledger`

---

### Task 8: Perbarui spec settlement H+1

**Files:**
- Modify: `docs/superpowers/specs/2026-12-07-settlement-h1-design.md` (bagian 4.1, 4.2, 4.3, 5 langkah 1 dan 2)

- [ ] **Step 1:** Ganti `transaction.inbound_entity` dengan `transaction.inbound` dan `transaction.outbound_entity` dengan `transaction.outbound`. Hapus langkah ingest trigger dari bagian 5.
- [ ] **Step 2:** Ganti `merchant_bank_accounts` dengan kolom rekening di `merchants.accounts` atau tabel terpisah, sesuai jawaban pertanyaan terbuka nomor 2.
- [ ] **Step 3:** Catat log settlement di `summary.settle_histories` dan saldo di `summary.balance_ledger`.
- [ ] **Step 4: Commit** `docs: align settlement spec with schema restructure`

---

### Task 9: Verifikasi akhir

**Files:**
- Modify: `docker-compose.yml` (baris 42 dan sekitarnya)

- [ ] **Step 1:** Tambahkan `000008` sampai `000011` ke `docker-compose.yml`. Saat ini hanya `000004` yang dipasang secara eksplisit sebagai file initdb. Pastikan urutan benar.
- [ ] **Step 2:** Jalankan `migrate up` ke database kosong, lalu `migrate down` sampai nol, lalu `migrate up` lagi. Ketiganya harus berhasil.
- [ ] **Step 3:** Jalankan migrasi dua kali pada database yang sama. Tidak boleh error (`IF NOT EXISTS`).
- [ ] **Step 4:** Jalankan `go test ./...` dan `go test -tags integration ./test/integration/...` dengan `TEST_DATABASE_DSN`. Laporkan hasil apa adanya.
- [ ] **Step 5: Commit** `chore(db): wire new migrations into compose and verify`

---

## Pertanyaan terbuka (perlu jawaban sebelum Task 5 dan 6)

1. **`transactions` → `transaction.inbound`.** Rencana ini menghapus mirror `inbound_entity` dan menjadikan tabel pembayaran sebagai `transaction.inbound` langsung. Alternatifnya tetap mirror, tetapi itu berarti dua tabel untuk satu data. Saya rekomendasikan pindah langsung.
2. **Rekening merchant.** Disimpan di `merchants.accounts` (kolom baru) atau tabel terpisah seperti di draf spec? Ini menentukan apakah H+1 perlu tabel rekening.
3. **`payment_networks`.** Diisi otomatis dari `channel_vendors`, atau diisi admin secara manual per merchant?
4. **Aturan saldo.** Kapan `active_balance` pindah ke `settle_balance`, dan kapan saldo dikurangi? Ini menentukan isi `balance_ledger`.
5. **Nama vendor `mitrdans`.** Tidak ada di kode. Saya asumsikan ini `MIDTRANS` (typo). Jika ini vendor baru, perlu modul adapter sendiri, dan rencana ini hanya menambah schema-nya.
6. **Riwayat migrasi.** Apakah `000001` sampai `000007` sudah pernah dijalankan di lingkungan selain lokal? Jika belum, migrasi `000001` sampai `000007` bisa ditulis ulang langsung, tanpa migrasi bertingkat. Rencana ini memakai migrasi bertingkat, yang aman untuk kedua kasus.
7. **Log HTTP umum (`public.http_exchanges`).** Tetap di `public`, atau dipindah ke schema per vendor? Rencana ini membiarkannya di `public` karena berisi request masuk dari merchant, bukan dari vendor.

---

**Self-review:**
- Cakupan: setiap permintaan (vendor schema, tiga tabel log, transaction, merchants, summary, public, spec) punya task.
- Konsistensi nama: `logs_transaction`, `logs_callback`, `logs_beneficiary`, `transaction.inbound`, `transaction.outbound`, `merchants.accounts`, `summary.settle_histories` dipakai sama di semua task.
- Ketidakpastian yang belum diselesaikan dicatat di pertanyaan terbuka, bukan diasumsikan diam-diam, kecuali `mitrdans` yang diasumsikan `MIDTRANS` dan ditandai.
