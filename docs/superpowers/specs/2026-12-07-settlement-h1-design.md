# Settlement H+1 dan Disbursement

- **Status:** Draf, menunggu persetujuan dan konfirmasi asumsi
- **Tanggal:** 2026-12-07
- **Cakupan:** Schema `transaction` (tabel `inbound_entity` dan `outbound_entity`), job settlement H+1, dan disbursement lewat XENDIT

## 1. Latar belakang

Saat ini `transactions` hanya mencatat pembayaran masuk (inbound). Belum ada pencatatan dana yang harus dicairkan ke merchant, dan belum ada cara mencairkannya. Dokumen ini menambahkan:

- Pencatatan transaksi masuk dan keluar dalam schema `transaction`.
- Job harian yang membuat settlement untuk transaksi H-1 (H+1 dari sisi transaksi).
- Pemanggilan disbursement ke XENDIT untuk setiap settlement.

## 2. Keputusan yang sudah diambil

| Topik | Keputusan |
|---|---|
| Bentuk tabel | Dua tabel terpisah dalam schema `transaction`: `inbound_entity` dan `outbound_entity` |
| Granularitas settlement | Per merchant per hari |
| Pencairan | Dikirim ke vendor (disbursement) |
| Vendor disbursement | XENDIT |
| Lokasi job | Worker yang sudah ada (`cmd/worker`) |

## 3. Pendekatan

**A. Job di worker yang sudah ada (dipilih).** Worker sudah menjalankan ticker dan `ReconciliationService`, jadi job settlement mengikuti pola yang sama. Tidak ada proses baru yang perlu dideploy.

**B. Binary `cmd/settlement` terpisah.** Isolasi lebih baik, tetapi menambah satu proses yang harus dideploy dan dipantau. Belum diperlukan pada tahap ini.

**C. Job membuat event, disbursement dikerjakan consumer NATS.** Retry lebih kuat, tetapi jauh lebih kompleks. Bisa dipertimbangkan nanti jika volume bertambah.

## 4. Model data

Schema: `transaction`.

### 4.1 `transaction.inbound_entity`

Satu baris per transaksi, apa pun statusnya (SUCCESS, FAILED, PENDING, dan seterusnya). Baris dibuat oleh trigger pada `public.transactions`, jadi transaksi gagal tetap tercatat. Hanya baris dengan `status = 'PENDING'` yang dipilih job settlement.

| Kolom | Tipe | Keterangan |
|---|---|---|
| `id` | UUID, PK | Dibuat saat baris dibuat |
| `transaction_id` | UUID, UNIQUE | Referensi ke `public.transactions.id`. Tanpa foreign key karena `transactions` adalah tabel partisi dengan PK `(id, created_at)` |
| `merchant_id` | VARCHAR(32) | |
| `vendor_code` | VARCHAR(16) | Referensi logis ke `vendors.code` |
| `gross_amount` | BIGINT | Nilai transaksi (`transactions.amount`) |
| `fee_amount` | BIGINT | Fee (`transactions.fee_amount`) |
| `refunded_amount` | BIGINT | Refund yang sudah diketahui saat settlement dihitung |
| `net_amount` | BIGINT | `gross_amount - fee_amount - refunded_amount` |
| `currency` | CHAR(3) | |
| `settlement_date` | DATE | Tanggal transaksi (H-1 saat job berjalan) |
| `outbound_id` | UUID, NULL | Diisi saat baris ini dimasukkan ke settlement |
| `transaction_status` | VARCHAR(24) | Cerminan `transactions.status` (PENDING, FAILED, SUCCESS, dan seterusnya) |
| `status` | VARCHAR(16) | `NOT_ELIGIBLE` (transaksi belum sukses atau gagal), `PENDING` (menunggu settlement), atau `SETTLED` (sudah masuk outbound, beku) |
| `created_at` | TIMESTAMPTZ | |

Indeks: `(merchant_id, settlement_date)`, `(status)`, `(outbound_id)`.

### 4.2 `transaction.outbound_entity`

Satu baris per settlement atau disbursement.

| Kolom | Tipe | Keterangan |
|---|---|---|
| `id` | UUID, PK | Dipakai sebagai `external_id` ke vendor |
| `type` | VARCHAR(16) | `SETTLEMENT` atau `DISBURSE` |
| `merchant_id` | VARCHAR(32) | |
| `vendor_code` | VARCHAR(16) | |
| `period_date` | DATE | Tanggal transaksi yang dicakup |
| `gross_amount` | BIGINT | Jumlah gross semua inbound yang tertaut |
| `fee_amount` | BIGINT | |
| `net_amount` | BIGINT | Nominal yang dicairkan |
| `currency` | CHAR(3) | |
| `destination_bank_code` | VARCHAR(32) | Snapshot rekening saat settlement dibuat |
| `destination_account_no` | VARCHAR(64) | Snapshot rekening saat settlement dibuat |
| `destination_account_name` | VARCHAR(128) | Snapshot rekening saat settlement dibuat |
| `status` | VARCHAR(24) | `PENDING`, `PROCESSING`, `SUCCESS`, `FAILED`, `PENDING_AMBIGUOUS` |
| `attempt` | SMALLINT | Jumlah pemanggilan ke vendor |
| `vendor_ref_id` | VARCHAR(128) | Referensi disbursement dari vendor |
| `last_error` | TEXT | |
| `created_at`, `updated_at` | TIMESTAMPTZ | |

Constraint: `UNIQUE (type, merchant_id, vendor_code, period_date)`. Job yang diulang tidak akan membuat settlement ganda.

### 4.3 Tabel baru: `merchant_bank_accounts`

Tabel `merchants` belum menyimpan data rekening. Tabel baru ini diperlukan agar disbursement punya tujuan.

| Kolom | Tipe | Keterangan |
|---|---|---|
| `merchant_id` | VARCHAR(32), PK | Referensi ke `merchants.id` |
| `bank_code` | VARCHAR(32) | |
| `account_no` | VARCHAR(64) | |
| `account_name` | VARCHAR(128) | |
| `status` | VARCHAR(16) | `ACTIVE` atau `INACTIVE` |
| `updated_at` | TIMESTAMPTZ | |

Rekening hanya dibaca dan di-snapshot saat settlement dibuat. Perubahan rekening setelah itu tidak mengubah settlement yang sudah ada.

## 5. Alur job settlement H+1

Job berjalan di worker sekitar pukul 01:00 WIB. Tanggal yang diproses adalah H-1 (zona waktu `Asia/Jakarta`).

1. **Ingest inbound.** Tidak perlu job. Trigger pada `public.transactions` mencatat setiap transaksi (semua status) ke `inbound_entity`, dan menjaga `transaction_status` serta `status` tetap sinkron. Payment path tidak diubah.
2. **Bentuk settlement.** Per `(merchant_id, vendor_code)`, dalam satu transaksi database:
   - buat baris `outbound_entity` dengan `type = SETTLEMENT` dan `status = PENDING`, dengan `ON CONFLICT` pada kunci unik;
   - tautkan semua inbound `PENDING` tanggal tersebut ke `outbound_id` dan ubah statusnya menjadi `SETTLED`.
3. **Disbursement.** Untuk setiap `outbound_entity` `SETTLEMENT` berstatus `PENDING`:
   - ubah status menjadi `PROCESSING` dan tambahkan `attempt`;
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

Endpoint, field, dan kode bank harus dicek ke dokumentasi resmi XENDIT sebelum implementasi. Dokumen ini belum memverifikasinya.

## 8. Penanganan error

| Kondisi | Perilaku |
|---|---|
| Job diulang untuk tanggal yang sama | Aman, karena constraint unik dan `external_id` yang stabil |
| Merchant belum punya rekening aktif | Settlement dibuat dengan status `FAILED` dan `last_error` berisi alasannya. Tidak ada pemanggilan vendor |
| Vendor menolak disbursement | `FAILED`. Tidak di-retry otomatis dengan `external_id` baru |
| Timeout ke vendor | `PENDING_AMBIGUOUS`, ditangani rekonsiliasi |
| Job gagal di tengah | Transaksi database menjaga konsistensi tahap 2. Tahap 3 dilanjutkan pada run berikutnya |

## 9. Pengujian

- **Unit:** perhitungan `net_amount` termasuk refund; pemetaan respons XENDIT ke status internal.
- **Integrasi (Postgres):** ingest inbound idempotent; pembentukan settlement idempotent; constraint unik; alur `PENDING` ke `SUCCESS` dan `FAILED`.
- **Integrasi (mock XENDIT):** `external_id` sama saat pemanggilan ulang; timeout menghasilkan `PENDING_AMBIGUOUS`.

## 10. Di luar cakupan

- Dashboard untuk settlement dan disbursement. Bisa ditambahkan setelah data tersedia.
- Pencairan ke vendor selain XENDIT.
- Rekonsiliasi otomatis `PENDING_AMBIGUOUS` terhadap status di XENDIT. Dicatat sebagai pekerjaan lanjutan.
- Endpoint admin untuk mengubah rekening merchant. Akan dibahas terpisah.

## 11. Pertanyaan terbuka

1. **Sumber data rekening merchant:** diisi lewat endpoint admin baru, atau dikirim dari sistem lain?
2. **Refund setelah settlement:** dikurangkan dari settlement berikutnya (seperti di bagian 6), atau cara lain?
3. **Zona waktu H+1:** saya asumsikan WIB (`Asia/Jakarta`). Konfirmasi?
4. **Dokumentasi XENDIT:** tim sudah punya akses dan kredensial disbursement untuk lingkungan sandbox?
