# Settlement H+1 dan Disbursement

- **Status:** Draf, model data sudah diimplementasikan (migrasi 000007–000011). Job settlement dan disbursement belum dibuat.
- **Tanggal:** 2026-12-07 (diperbarui 2026-12-08 mengikuti restrukturisasi schema)
- **Cakupan:** Schema `transaction` (tabel `inbound` dan `outbound`), job settlement H+1, dan disbursement lewat XENDIT

## 1. Latar belakang

Saat ini `transaction.inbound` mencatat pembayaran masuk, termasuk status settlement-nya. Belum ada job yang membentuk settlement, dan belum ada cara mencairkannya. Dokumen ini menambahkan:

- Pencatatan transaksi masuk dan keluar dalam schema `transaction`.
- Job harian yang membuat settlement untuk transaksi H-1 (H+1 dari sisi transaksi).
- Pemanggilan disbursement ke XENDIT untuk setiap settlement.

## 2. Keputusan yang sudah diambil

| Topik | Keputusan |
|---|---|
| Bentuk tabel | `transaction.inbound` (pembayaran masuk, sumber kebenaran) dan `transaction.outbound` (settlement dan disbursement) |
| Mirror tabel | Tidak ada. Draf awal memakai `inbound_entity` sebagai salinan `public.transactions`; ini dihapus, dan field settlement dipindah ke `transaction.inbound` |
| Granularitas settlement | Per merchant per vendor per hari |
| Pencairan | Dikirim ke vendor (disbursement) |
| Vendor disbursement | XENDIT |
| Lokasi job | Worker yang sudah ada (`cmd/worker`) |
| Saldo | Riwayat di `summary.balance_ledger`, saldo di `merchants.balances` (tidak boleh negatif) |

## 3. Pendekatan

**A. Job di worker yang sudah ada (dipilih).** Worker sudah menjalankan ticker dan `ReconciliationService`, jadi job settlement mengikuti pola yang sama. Tidak ada proses baru yang perlu dideploy.

**B. Binary `cmd/settlement` terpisah.** Isolasi lebih baik, tetapi menambah satu proses yang harus dideploy dan dipantau. Belum diperlukan pada tahap ini.

**C. Job membuat event, disbursement dikerjakan consumer NATS.** Retry lebih kuat, tetapi jauh lebih kompleks. Bisa dipertimbangkan nanti jika volume bertambah.

## 4. Model data

### 4.1 `transaction.inbound`

Satu baris per pembayaran, apa pun statusnya. Tabel ini adalah tabel `transactions` yang dipindah schema-nya; kolom pembayaran tidak berubah. Kolom settlement ditambahkan dan dihitung oleh trigger `trg_inbound_settlement_fields` saat baris dibuat, dan setiap kali `status` atau nominal berubah.

Partisi bulanan (`inbound_2026_12`, `inbound_2027_01`, `inbound_default`) ada di bawah tabel ini.

| Kolom | Tipe | Keterangan |
|---|---|---|
| `id`, `merchant_id`, `order_id`, `vendor_code`, `payment_channel` | | Kolom pembayaran (lihat `000001`) |
| `amount`, `fee_amount`, `refunded_amount`, `currency`, `status` | | Kolom pembayaran. `refunded_amount` berubah saat ada refund |
| `settlement_status` | VARCHAR(16) | `NOT_ELIGIBLE` (belum sukses), `PENDING` (menunggu settlement), `SETTLED` (sudah masuk outbound, beku) |
| `settlement_date` | DATE | Tanggal transaksi dalam WIB |
| `net_amount` | BIGINT | `amount - fee_amount - refunded_amount` saat dihitung. Beku setelah `SETTLED` |
| `settled_at` | TIMESTAMPTZ, NULL | Waktu baris menjadi `SETTLED` |
| `settled_task_id` | VARCHAR(64), NULL | ID task job settlement yang memasukkan baris ini. Tidak ada FK ke `transaction.outbound` |

Aturan trigger:
- Baris `SETTLED` tidak pernah dihitung ulang. Refund setelah settlement mengubah `refunded_amount` pada pembayaran, tetapi `net_amount` tetap nilai saat settlement dibentuk.
- Update lain yang tidak mengubah status atau nominal (misalnya job yang mengisi `settlement_status`) dibiarkan apa adanya.

Indeks: `(merchant_id, settlement_date)`, `(settlement_date, merchant_id) WHERE settlement_status = 'PENDING'`.

### 4.2 `transaction.outbound`

Satu baris per settlement atau disbursement. Dulu bernama `outbound_entity`.

| Kolom | Tipe | Keterangan |
|---|---|---|
| `id` | UUID, PK | Dipakai sebagai `external_id` ke vendor |
| `type` | VARCHAR(16) | `SETTLEMENT` atau `DISBURSE` |
| `merchant_id` | VARCHAR(32) | |
| `vendor_code` | VARCHAR(16) | FK ke `vendors` |
| `period_date` | DATE | Tanggal transaksi yang dicakup |
| `gross_amount`, `fee_amount`, `net_amount` | BIGINT | Nominal settlement |
| `currency` | CHAR(3) | |
| `destination_bank_code`, `destination_account_no`, `destination_account_name` | | Snapshot rekening saat settlement dibuat |
| `status` | VARCHAR(24) | `PENDING`, `PROCESSING`, `SUCCESS`, `FAILED`, `PENDING_AMBIGUOUS` |
| `attempt` | SMALLINT | Jumlah pemanggilan ke vendor |
| `vendor_ref_id`, `last_error` | | Referensi disbursement dari vendor dan error terakhir |
| `created_at`, `updated_at` | TIMESTAMPTZ | |

Constraint: `UNIQUE (type, merchant_id, vendor_code, period_date)`. Job yang diulang tidak akan membuat settlement ganda.

### 4.3 `merchants` (akun dan saldo)

| Tabel | Isi |
|---|---|
| `merchants.accounts` | Akun merchant (dulu `public.merchants`) |
| `merchants.balances` | `active_balance` dan `settle_balance`, keduanya `CHECK (>= 0)` |
| `merchants.payment_networks` | Vendor dan channel yang dipakai merchant. Diisi awal dari transaksi yang sudah ada |

Rekening merchant untuk disbursement belum termasuk migrasi ini. Lihat pertanyaan terbuka nomor 2.

### 4.4 `summary`

| Tabel | Isi |
|---|---|
| `summary.settle_histories` | Setiap perubahan status settlement atau disbursement (`from_status`, `to_status`, `attempt`, `vendor_ref_id`, `last_error`). Ditulis dalam transaksi yang sama dengan perubahan status |
| `summary.balance_ledger` | Setiap kredit atau debit saldo (`direction`, `bucket`, `amount`, `balance_after`, referensi). Ditulis bersama perubahan `merchants.balances` dalam satu transaksi |
| `summary.mv_monthly_settlement` | Ringkasan bulanan, dipindah dari `public` |

## 5. Alur job settlement H+1

Job berjalan di worker sekitar pukul 01:00 WIB. Tanggal yang diproses adalah H-1 (zona waktu `Asia/Jakarta`).

1. **Ingest inbound.** Tidak perlu job. Pembayaran sudah tercatat di `transaction.inbound` dengan `settlement_status` yang dihitung trigger. Payment path tidak diubah.
2. **Bentuk settlement.** Per `(merchant_id, vendor_code)`, dalam satu transaksi database:
   - buat baris `transaction.outbound` dengan `type = SETTLEMENT` dan `status = PENDING`, dengan `ON CONFLICT` pada kunci unik;
   - ubah semua inbound `PENDING` tanggal tersebut menjadi `SETTLED`, isi `settled_at` dan `settled_task_id`;
   - tulis `summary.settle_histories` untuk status awal.
3. **Disbursement.** Untuk setiap `outbound` `SETTLEMENT` berstatus `PENDING`:
   - ubah status menjadi `PROCESSING` dan tambahkan `attempt`, lalu catat di `summary.settle_histories`;
   - panggil API disbursement XENDIT dengan `external_id = outbound.id`;
   - sukses: status `SUCCESS` dan simpan `vendor_ref_id`;
   - ditolak vendor: status `FAILED` dan simpan `last_error`;
   - timeout atau error ambigu: status `PENDING_AMBIGUOUS`, lalu direkonsiliasi. Prinsipnya sama dengan pembayaran.

Karena `external_id` tetap sama, pemanggilan ulang tidak menggandakan pencairan di sisi XENDIT.

## 6. Perilaku refund

Refund setelah settlement dicairkan tidak mengubah settlement yang sudah `SUCCESS`. Jumlahnya dikurangkan dari settlement berikutnya. Refund yang terjadi sebelum job H+1 berjalan dikurangkan dari `net_amount` saat settlement dibentuk. Detail mekanisme "refund setelah cair" perlu dibuat di tahap implementasi, karena ini memerlukan baris outbound terpisah atau nilai negatif. Lihat pertanyaan terbuka nomor 2.

## 7. Adapter XENDIT disbursement

Adapter `xendit` belum punya fitur disbursement. Yang perlu ditambahkan:

- Metode disbursement pada adapter, dengan `external_id`, kode bank, nomor rekening, nama penerima, nominal, dan deskripsi.
- Pemetaan respons ke status internal.
- Pemetaan kode bank internal ke kode bank XENDIT.
- Tes dengan server mock.
- Pencatatan panggilan dan callback di `vendor_xendit.logs_transaction` dan `vendor_xendit.logs_callback` (sudah tersedia).

Endpoint, field, dan kode bank harus dicek ke dokumentasi resmi XENDIT sebelum implementasi. Dokumen ini belum memverifikasinya.

## 8. Penanganan error

| Kondisi | Perilaku |
|---|---|
| Job diulang untuk tanggal yang sama | Aman, karena constraint unik dan `external_id` yang stabil |
| Merchant belum punya rekening aktif | Settlement dibuat dengan status `FAILED` dan `last_error` berisi alasannya. Tidak ada pemanggilan vendor |
| Vendor menolak disbursement | `FAILED`. Tidak di-retry otomatis dengan `external_id` baru |
| Timeout ke vendor | `PENDING_AMBIGUOUS`, ditangani rekonsiliasi |
| Job gagal di tengah | Transaksi database menjaga konsistensi tahap 2. Tahap 3 dilanjutkan pada run berikutnya |
| Saldo akan negatif | Ditolak oleh `CHECK` pada `merchants.balances`, dilaporkan sebagai error validasi |

## 9. Pengujian

- **Unit:** perhitungan `net_amount` termasuk refund; pemetaan respons XENDIT ke status internal; normalisasi nomor HP dan nomor rekening.
- **Integrasi (Postgres):** pembayaran sukses menjadi `PENDING`; baris `SETTLED` beku setelah refund; pembentukan settlement idempotent; constraint unik; saldo tidak negatif; riwayat settlement dan ledger saldo tercatat.
- **Integrasi (mock XENDIT):** `external_id` sama saat pemanggilan ulang; timeout menghasilkan `PENDING_AMBIGUOUS`.

## 10. Di luar cakupan

- Dashboard untuk settlement dan disbursement. Bisa ditambahkan setelah data tersedia.
- Pencairan ke vendor selain XENDIT.
- Rekonsiliasi otomatis `PENDING_AMBIGUOUS` terhadap status di XENDIT. Dicatat sebagai pekerjaan lanjutan.
- Endpoint admin untuk mengubah rekening merchant. Akan dibahas terpisah.
- Job settlement dan disbursement itu sendiri. Model data-nya sudah siap, tetapi job belum dibuat.

## 11. Pertanyaan terbuka

1. **Sumber data rekening merchant:** diisi lewat endpoint admin baru, atau dikirim dari sistem lain?
2. **Refund setelah settlement:** dikurangkan dari settlement berikutnya (seperti di bagian 6), atau cara lain? Rekening merchant juga belum punya tabel sendiri; usul: `merchants.bank_accounts`, ditambahkan saat pertanyaan 1 dijawab.
3. **Zona waktu H+1:** saya asumsikan WIB (`Asia/Jakarta`). Konfirmasi?
4. **Dokumentasi XENDIT:** tim sudah punya akses dan kredensial disbursement untuk lingkungan sandbox?
5. **Aturan saldo:** kapan `active_balance` pindah ke `settle_balance`, dan kapan saldo dikurangi? Ini menentukan isi `summary.balance_ledger`.
