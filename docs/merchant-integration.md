# Panduan Integrasi Merchant

Panduan ini untuk developer merchant yang menghubungkan sistemnya ke API Payment Aggregator. Dengan API ini Anda membuat pembayaran, menerima pemberitahuan saat pelanggan membayar, lalu membatalkan atau mengembalikan dana bila perlu.

Daftar isi: [Persiapan](#1-persiapan) · [Alur](#2-alur-pembayaran) · [Request pertama](#3-request-pertama) · [Tanda tangan](#4-tanda-tangan-request) · [Idempotency](#5-idempotency-key) · [Endpoint](#6-endpoint) · [Status](#7-status-pembayaran) · [Callback](#8-callback) · [Error](#9-error) · [Contoh kode](#10-contoh-kode) · [Checklist](#11-checklist-sebelum-live)

## 1. Persiapan

Minta data berikut ke tim Payment Aggregator:

| Data | Kegunaan |
|---|---|
| Base URL | Alamat API. Di panduan ini ditulis `$BASE_URL`. |
| API key | Mengenali merchant Anda. Dikirim di header `X-API-Key`. |
| HMAC secret | Menandatangani request Anda. Tidak pernah dikirim. |
| Callback secret | Memeriksa keaslian callback yang Anda terima. Tanpa ini, callback tidak dikirim. |
| Daftar channel | Kode metode pembayaran yang aktif untuk Anda, misalnya `QRIS` dan `VA_BCA`. |

Beri tahu juga URL callback default Anda.

Simpan kedua secret di server. Jangan menaruhnya di aplikasi mobile, di halaman web, atau di repositori kode.

## 2. Alur pembayaran

1. Server Anda memanggil `POST /v1/payments`.
2. Jawabannya berisi `payment_code` (QR atau nomor VA) atau `payment_url` (halaman pembayaran). Tampilkan ke pelanggan.
3. Pelanggan membayar.
4. Kami mengirim callback ke server Anda dengan status `SUCCESS`.
5. Server Anda memeriksa tanda tangan callback, mencocokkan nominal, lalu memproses pesanan.

Jangan menganggap pembayaran lunas dari jawaban langkah 2 atau dari halaman yang dilihat pelanggan. Patokannya hanya status `SUCCESS`, dari callback atau dari `GET /v1/payments/{id}`.

## 3. Request pertama

Simpan sebagai `agg.sh`. Butuh `curl` dan `openssl`.

```bash
#!/usr/bin/env bash
# Pemakaian: agg.sh METHOD PATH [BODY] [IDEMPOTENCY_KEY]
# Butuh variabel lingkungan: BASE_URL, API_KEY, HMAC_SECRET
set -euo pipefail
METHOD=$1 TARGET=$2 BODY=${3:-} IDEM=${4:-$(openssl rand -hex 16)}
TS=$(date +%s)
NONCE=$(openssl rand -hex 16)
BODY_HASH=$(printf '%s' "$BODY" | openssl dgst -sha256 -hex | awk '{print $NF}')
SIGNATURE=$(printf '%s' "$METHOD:${TARGET%%\?*}:$TS:$NONCE:$BODY_HASH" |
  openssl dgst -sha256 -hmac "$HMAC_SECRET" -hex | awk '{print $NF}')

ARGS=(-sS -X "$METHOD" "$BASE_URL$TARGET"
  -H "X-API-Key: $API_KEY" -H "X-Timestamp: $TS"
  -H "X-Nonce: $NONCE" -H "X-Signature: $SIGNATURE")
[ "$METHOD" = POST ] && ARGS+=(-H "Idempotency-Key: $IDEM")
[ -n "$BODY" ] && ARGS+=(-H "Content-Type: application/json" --data-raw "$BODY")
curl "${ARGS[@]}"
```

Cek kredensial dulu. Merchant baru mendapat `{"data":[],"next_cursor":""}`:

```bash
export BASE_URL=https://... API_KEY=... HMAC_SECRET=...
bash agg.sh GET '/v1/payments?limit=5'
```

Lalu buat pembayaran:

```bash
bash agg.sh POST /v1/payments '{"order_id":"INV-1001","amount":150000,"channel":"QRIS"}'
```

## 4. Tanda tangan request

Setiap request ke `/v1/payments` dan `/v1/reports` wajib membawa empat header:

| Header | Isi |
|---|---|
| `X-API-Key` | API key Anda |
| `X-Timestamp` | Waktu sekarang, Unix epoch dalam **detik**. Selisih maksimal 300 detik dari jam server kami. |
| `X-Nonce` | Nilai acak yang baru untuk setiap request, misalnya UUID |
| `X-Signature` | Tanda tangan, hex |

Cara menghitungnya:

```
string_to_sign = METHOD + ":" + PATH + ":" + X-Timestamp + ":" + X-Nonce + ":" + hex(SHA256(body))
X-Signature    = hex(HMAC_SHA256(HMAC secret, string_to_sign))
```

- `METHOD` memakai huruf besar.
- `PATH` tanpa domain dan tanpa query string. Untuk `/v1/payments?limit=5`, pakai `/v1/payments`.
- `body` adalah byte yang benar-benar dikirim. Buat string JSON sekali, tanda tangani string itu, lalu kirim string yang sama.
- Tanpa body (GET dan cancel), pakai hash dari string kosong.
- HMAC secret dipakai sebagai teks apa adanya. Jangan di-decode dari hex.

Cocokkan kode Anda dengan contoh ini:

| | Nilai |
|---|---|
| HMAC secret | `contoh-secret` |
| Method dan path | `POST`, `/v1/payments` |
| `X-Timestamp` | `1766200000` |
| `X-Nonce` | `nonce-contoh-1` |
| Body | `{"order_id":"INV-1001","amount":150000,"channel":"QRIS"}` |
| Hash body | `41f7bfc9a26fb7be8a8a4789d5b6d92f785884ba31338fa6c50a6b939c05cfab` |
| **`X-Signature`** | `fcdb51315209cc2535c9a534de001cbb9ba198ab2e2bcb8bbeecdad8335d64d5` |

## 5. Idempotency-Key

Semua `POST` wajib membawa header `Idempotency-Key` (maksimal 128 karakter). Header ini mencegah pembayaran atau refund ganda saat Anda mengulang request.

Buat satu key untuk satu operasi, simpan di database Anda sebelum mengirim request, lalu pakai key yang sama jika harus mengulang operasi itu.

| Yang terjadi | Tindakan |
|---|---|
| Timeout atau koneksi putus | Ulangi dengan key dan body yang **sama** |
| Jawaban 5xx | Ulangi dengan key dan body yang **sama**, beri jeda |
| 409 `IDEMPOTENCY_IN_PROGRESS` | Request pertama masih berjalan. Tunggu sebentar, lalu ulangi dengan key yang sama. |
| Jawaban 400 | Perbaiki request, lalu kirim dengan key **baru** |
| 422 `IDEMPOTENCY_CONFLICT` | Key sudah dipakai untuk body atau endpoint lain. Pakai key baru. |

Mengulang request yang sudah berhasil mengembalikan jawaban pertama, bukan status terkini. Untuk status terkini, pakai `GET /v1/payments/{id}`.

Setiap pengulangan tetap butuh `X-Timestamp`, `X-Nonce`, dan `X-Signature` yang baru. Yang tetap sama hanya `Idempotency-Key` dan body.

> **`order_id` tidak mencegah pembayaran ganda.** Dua request dengan `order_id` sama tetapi `Idempotency-Key` berbeda menghasilkan dua pembayaran.

## 6. Endpoint

| Method dan path | Fungsi |
|---|---|
| `POST /v1/payments` | [Buat pembayaran](#buat-pembayaran) |
| `GET /v1/payments/{id}` | [Lihat satu pembayaran](#lihat-satu-pembayaran) |
| `GET /v1/payments` | [Daftar pembayaran](#daftar-pembayaran) |
| `POST /v1/payments/{id}/cancel` | [Batalkan pembayaran](#batalkan-pembayaran) |
| `POST /v1/payments/{id}/refunds` | [Refund](#refund) |
| `GET /v1/reports/monthly` | [Laporan bulanan](#laporan) |
| `GET /v1/reports/quarterly` | [Laporan triwulan](#laporan) |

Semua nominal adalah bilangan bulat dalam rupiah, tanpa desimal: `150000` berarti Rp150.000. Waktu memakai format ISO 8601.

### Buat pembayaran

`POST /v1/payments`

| Field | Tipe | Wajib | Keterangan |
|---|---|---|---|
| `order_id` | string | Ya | Nomor pesanan Anda, maksimal 64 karakter |
| `amount` | integer | Ya | Nominal, lebih dari 0 |
| `channel` | string | Ya | Kode metode pembayaran, misalnya `QRIS` atau `VA_BCA` |
| `currency` | string | Tidak | Default `IDR` |
| `callback_url` | string | Tidak | Tujuan callback untuk pembayaran ini. Harus `https://`, bukan `localhost` atau IP privat, maksimal 2048 karakter. Jika kosong, dipakai URL default merchant Anda. |
| `customer.name` | string | Tidak | Nama pelanggan |
| `customer.email` | string | Tidak | Email pelanggan |
| `preferred_vendor` | string | Tidak | Vendor yang dicoba lebih dulu, jika tersedia di channel itu. Biasanya tidak perlu diisi. |

```json
{
  "order_id": "INV-1001",
  "amount": 150000,
  "currency": "IDR",
  "channel": "QRIS",
  "callback_url": "https://toko.example/callback/pembayaran",
  "customer": { "name": "Budi Santoso", "email": "budi@example.com" }
}
```

Jawaban `202`:

```json
{
  "id": "0193b7a0-0000-7000-8000-000000000001",
  "merchant_id": "MRC-0001",
  "order_id": "INV-1001",
  "idempotency_key": "bayar-INV-1001-1",
  "vendor_code": "DOKU_QRIS",
  "vendor_ref_id": "0193b7a0-0000-7000-8000-000000000001",
  "channel": "QRIS",
  "amount": 150000,
  "fee_amount": 1050,
  "refunded_amount": 0,
  "currency": "IDR",
  "status": "PENDING",
  "payment_code": "00020101021226400012ID.DOKU…6304XXXX",
  "payment_method": "QRIS",
  "callback_url": "https://toko.example/callback/pembayaran",
  "expires_at": "2026-12-11T08:00:00Z",
  "created_at": "2026-12-10T08:00:00Z",
  "updated_at": "2026-12-10T08:00:00Z"
}
```

| Field | Keterangan |
|---|---|
| `id` | ID pembayaran. **Simpan**, karena dipakai untuk cek status, cancel, dan refund. |
| `status` | Lihat [Status pembayaran](#7-status-pembayaran) |
| `payment_method` | Menentukan apa yang ditampilkan ke pelanggan, lihat tabel berikutnya |
| `payment_code` | String QR atau nomor VA |
| `payment_url` | Halaman pembayaran |
| `expires_at` | Batas waktu bayar |
| `fee_amount` | Biaya transaksi |
| `refunded_amount` | Total yang sudah di-refund |
| `paid_at` | Waktu dibayar, ada setelah lunas |
| `vendor_code`, `vendor_ref_id` | Vendor yang memproses dan nomor referensinya. Simpan untuk keperluan bantuan teknis. |

Field yang kosong tidak disertakan di jawaban.

| `payment_method` | Yang Anda tampilkan |
|---|---|
| `QRIS` | Ubah `payment_code` menjadi gambar QR. Jangan mengubah isinya. |
| `VIRTUAL_ACCOUNT`, atau diawali `VIRTUAL_ACCOUNT_` | Tampilkan `payment_code` sebagai nomor virtual account |
| `CHECKOUT_LINK` | Arahkan pelanggan ke `payment_url` |

Periksa `payment_method` di setiap jawaban. Channel yang sama bisa menghasilkan instruksi yang berbeda: `VA_BCA`, misalnya, dapat berupa nomor VA atau halaman pembayaran, tergantung vendor yang melayani.

**Jika `status` adalah `PENDING_AMBIGUOUS`**, vendor tidak menjawab tepat waktu sehingga jawabannya tidak berisi `payment_code` maupun `payment_url`. Pelanggan tidak bisa membayar dengan transaksi ini. Buat pembayaran baru dengan `Idempotency-Key` baru. Abaikan transaksi yang lama: statusnya bisa berubah menjadi `FAILED` kemudian, tetapi pada sebagian vendor tetap `PENDING_AMBIGUOUS`.

### Lihat satu pembayaran

`GET /v1/payments/{id}`

Jawaban `200` berisi field yang sama dengan jawaban pembuatan pembayaran. ID yang tidak ada, atau milik merchant lain, dijawab `404 NOT_FOUND`.

Gunakan callback sebagai sumber utama, dan endpoint ini sebagai cadangan saat callback tidak kunjung datang.

### Daftar pembayaran

`GET /v1/payments`, diurutkan dari yang terbaru.

| Query | Keterangan |
|---|---|
| `limit` | 1–100, default 50. Nilai di luar rentang dianggap 50. |
| `status` | Saring menurut status, misalnya `SUCCESS` (huruf besar) |
| `cursor` | Isi dengan `next_cursor` dari halaman sebelumnya |

```json
{
  "data": [ { "id": "…", "order_id": "INV-1001", "status": "SUCCESS" } ],
  "next_cursor": "MTc2NjIw…"
}
```

Ulangi dengan `cursor` sampai `next_cursor` kosong (`""`). Pencarian menurut `order_id` belum tersedia, jadi simpan `id` di sistem Anda.

### Batalkan pembayaran

`POST /v1/payments/{id}/cancel`, tanpa body.

Hanya untuk pembayaran berstatus `PENDING`. Jawaban `200` berisi pembayaran dengan status `CANCELLED`.

| Error | Artinya |
|---|---|
| 409 `INVALID_STATE_TRANSITION` | Pembayaran sudah dibayar, kedaluwarsa, atau sudah dibatalkan |
| 400 `VALIDATION_ERROR` | Vendor menolak, atau tidak mendukung pembatalan. Biarkan pembayaran kedaluwarsa. |
| 503 `VENDOR_UNAVAILABLE` | Vendor tidak menjawab, pembayaran belum dibatalkan. Ulangi dengan key yang sama. |

### Refund

`POST /v1/payments/{id}/refunds`

| Field | Tipe | Wajib | Keterangan |
|---|---|---|---|
| `amount` | integer | Ya | Nominal refund, lebih dari 0 dan tidak melebihi sisa yang belum di-refund |
| `reason` | string | Tidak | Alasan refund |

```bash
bash agg.sh POST "/v1/payments/$ID/refunds" '{"amount":50000,"reason":"barang habis"}' refund-INV-1001-1
```

Hanya untuk pembayaran `SUCCESS` atau `PARTIALLY_REFUNDED`. Anda bisa melakukan beberapa refund sebagian, satu per satu. Jawaban `200` berisi pembayaran dengan `refunded_amount` terbaru dan status `PARTIALLY_REFUNDED` atau `REFUNDED`.

| Error | Tindakan |
|---|---|
| 503 `REFUND_OUTCOME_UNKNOWN` | Vendor tidak memberi jawaban pasti, jadi refund **mungkin sudah terjadi**. Ulangi dengan key dan nominal yang sama. Jangan membuat refund baru dengan nominal lain. |
| 409 `REFUND_IN_PROGRESS` | Refund lain untuk pembayaran ini sedang berjalan. Tunggu, lalu ulangi. |
| 409 `REFUND_UNRESOLVED` | Hasil refund sebelumnya belum pasti. Hubungi kami dengan menyertakan `request_id`. |
| 409 `INVALID_STATE_TRANSITION` | Pembayaran belum lunas, atau sudah di-refund penuh |
| 400 `VALIDATION_ERROR` | Nominal salah atau melebihi sisa, atau vendor menolak refund |

### Laporan

`GET /v1/reports/monthly?year=2026&month=12`: satu baris per vendor. Tanpa parameter, dipakai bulan berjalan.

```json
{
  "data": [
    {
      "merchant_id": "MRC-0001",
      "vendor_code": "DOKU_QRIS",
      "periode_bulan": "2026-12-01",
      "total_transaksi": 40,
      "transaksi_sukses": 37,
      "total_gmv_sukses": 5550000,
      "total_pendapatan_fee": 38850,
      "success_rate_persen": 92.5
    }
  ]
}
```

`GET /v1/reports/quarterly?year=2026&quarter=4`: total satu triwulan.

```json
{
  "data": [
    {
      "merchant_id": "MRC-0001",
      "tahun": 2026,
      "kuartal": 4,
      "total_sukses": 37,
      "gmv_kuartalan": 5550000,
      "fee_kuartalan": 38850
    }
  ]
}
```

| Field | Arti |
|---|---|
| `periode_bulan` | Tanggal pertama bulan laporan |
| `total_transaksi` | Semua transaksi, apa pun statusnya |
| `transaksi_sukses` (triwulan: `total_sukses`) | Jumlah transaksi `SUCCESS` |
| `total_gmv_sukses` (triwulan: `gmv_kuartalan`) | Total nominal transaksi `SUCCESS` |
| `total_pendapatan_fee` (triwulan: `fee_kuartalan`) | Total biaya transaksi `SUCCESS` |
| `success_rate_persen` | Persentase transaksi `SUCCESS` |

Periode dihitung dalam WIB menurut waktu transaksi **dibuat**. Transaksi yang sudah di-refund, penuh atau sebagian, tidak lagi dihitung sebagai `SUCCESS`. `data` kosong jika tidak ada transaksi.

## 7. Status pembayaran

| Status | Arti | Final? |
|---|---|---|
| `PENDING` | Menunggu pelanggan membayar | Tidak |
| `PENDING_AMBIGUOUS` | Vendor belum memberi jawaban pasti saat pembayaran dibuat | Tidak |
| `SUCCESS` | Sudah dibayar | Tidak, masih bisa di-refund |
| `FAILED` | Gagal | Ya |
| `EXPIRED` | Lewat batas waktu | Ya |
| `CANCELLED` | Dibatalkan | Ya |
| `PARTIALLY_REFUNDED` | Sebagian dana dikembalikan | Tidak, sisanya masih bisa di-refund |
| `REFUNDED` | Seluruh dana dikembalikan | Ya |

## 8. Callback

Kami mengirim `POST` ke URL callback Anda saat status menjadi `SUCCESS`, `FAILED`, `EXPIRED`, `CANCELLED`, `PARTIALLY_REFUNDED`, atau `REFUNDED`. Tujuannya `callback_url` pada pembayaran itu, atau URL default merchant Anda. Tergantung vendornya, callback bisa datang beberapa menit setelah pelanggan membayar.

```http
POST /callback/pembayaran HTTP/1.1
Content-Type: application/json
X-Callback-Id: 0193b7c2-6f3e-7a10-9c1d-2f4e8a1b0c55
X-Callback-Timestamp: 1796890530
X-Callback-Signature: <64 karakter hex>

{
  "callback_id": "0193b7c2-6f3e-7a10-9c1d-2f4e8a1b0c55",
  "type": "PAYMENT",
  "trigger": "AUTO",
  "event_time": "2026-12-10T08:15:30Z",
  "data": {
    "transaction_id": "0193b7a0-0000-7000-8000-000000000001",
    "order_id": "INV-1001",
    "status": "SUCCESS",
    "amount": 150000,
    "fee_amount": 1050,
    "refunded_amount": 0,
    "currency": "IDR",
    "channel": "QRIS",
    "payment_method": "QRIS",
    "paid_at": "2026-12-10T08:15:28Z"
  }
}
```

`data.status` adalah status yang diberitakan callback ini. `trigger` bernilai `AUTO`, atau `MANUAL` jika dikirim ulang oleh tim kami.

### Yang harus dilakukan server Anda

1. **Periksa tanda tangan** dengan callback secret (bukan HMAC secret):
   ```
   X-Callback-Signature = hex(HMAC_SHA256(callback secret, X-Callback-Timestamp + "." + body mentah))
   ```
   Pakai body persis seperti diterima, sebelum di-parse.
2. **Tolak callback lama**, yaitu yang `X-Callback-Timestamp`-nya berselisih lebih dari 5 menit.
3. **Abaikan duplikat.** Pengiriman ulang otomatis memakai `callback_id` yang sama. Pengiriman manual memakai `callback_id` baru, jadi periksa juga apakah pesanan sudah diproses.
4. **Cocokkan** `order_id` dan `amount` dengan data pesanan Anda.
5. **Jawab 2xx dalam 10 detik.** Simpan callback dulu, kerjakan proses yang lama belakangan.

Jawaban selain 2xx, termasuk redirect, dianggap gagal. Kami mencoba lagi setelah 1 menit, 10 menit, 1 jam, 6 jam, lalu 18 jam (total 6 kali). Setelah itu callback berhenti, jadi cek pembayaran yang masih menggantung dengan `GET /v1/payments/{id}`.

Callback bisa datang tidak berurutan. Jika ragu, ambil status terkini dengan `GET /v1/payments/{id}`.

### Callback pencairan dana

Untuk pencairan dana ke rekening Anda, `type` bernilai `SETTLEMENT` atau `DISBURSE` dan isi `data` berbeda. Periksa `type` sebelum membaca `data`, dan jawab 2xx untuk jenis yang tidak Anda pakai.

```json
{
  "callback_id": "0193b7c2-6f3e-7a10-9c1d-2f4e8a1b0c55",
  "type": "SETTLEMENT",
  "trigger": "AUTO",
  "event_time": "2026-12-10T09:00:00Z",
  "data": {
    "transaction_id": "0193b7a0-0000-7000-8000-000000000001",
    "period_date": "2026-12-09",
    "status": "SUCCESS",
    "gross_amount": 5000000,
    "fee_amount": 35000,
    "net_amount": 4965000,
    "currency": "IDR",
    "destination_bank_code": "BNI"
  }
}
```

## 9. Error

Semua error memakai bentuk yang sama:

```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "validation failed: order_id, amount > 0, and channel are required",
    "request_id": "req_0781b09f-de65-4183-b7b9-85b15c33a651"
  }
}
```

Tentukan tindakan dari `code`, bukan dari `message`, karena teks pesan bisa berubah. Catat `request_id` dan sertakan saat menghubungi kami. Nilai itu juga ada di header jawaban `X-Request-ID`.

| HTTP | `code` | Penyebab dan tindakan |
|---|---|---|
| 400 | `VALIDATION_ERROR` | Isi request salah, channel tidak tersedia, atau vendor menolak. Baca `message`, perbaiki, kirim dengan `Idempotency-Key` baru. |
| 401 | `UNAUTHORIZED` | Header autentikasi kurang, API key salah, atau merchant tidak aktif |
| 401 | `TIMESTAMP_EXPIRED` | Jam server Anda meleset lebih dari 300 detik. Aktifkan NTP. |
| 401 | `INVALID_SIGNATURE` | Tanda tangan salah, lihat daftar di bawah |
| 404 | `NOT_FOUND` | Pembayaran tidak ditemukan |
| 409 | `REPLAY_DETECTED` | `X-Nonce` sudah pernah dipakai. Buat nonce baru. |
| 409 | `IDEMPOTENCY_IN_PROGRESS` | Request dengan key ini masih diproses. Tunggu, lalu ulangi. |
| 409 | `INVALID_STATE_TRANSITION` | Aksi tidak berlaku untuk status saat ini. Ambil status terkini. |
| 409 | `REFUND_IN_PROGRESS`, `REFUND_UNRESOLVED` | Lihat [Refund](#refund) |
| 422 | `IDEMPOTENCY_CONFLICT` | Key dipakai untuk request yang berbeda |
| 500 | `INTERNAL_ERROR` | Gangguan di sisi kami. Ulangi dengan key yang sama. |
| 503 | `VENDOR_UNAVAILABLE` | Vendor sedang terganggu. Ulangi dengan key yang sama, atau tawarkan metode lain dengan key baru. |
| 503 | `REFUND_OUTCOME_UNKNOWN` | Lihat [Refund](#refund) |

Pembuatan pembayaran yang ditolak vendor bisa tetap tercatat sebagai transaksi `FAILED`. Anda mungkin melihatnya di daftar pembayaran dan menerima callback `FAILED` untuknya.

**Jika mendapat `INVALID_SIGNATURE`**, periksa:

- Body yang ditandatangani sama persis dengan yang dikirim, termasuk spasi dan urutan field.
- `PATH` tidak memuat domain maupun query string.
- `X-Timestamp` dan `X-Nonce` di header sama dengan yang ditandatangani.
- Secret yang dipakai adalah HMAC secret, bukan callback secret, tanpa spasi atau baris baru.
- Hasil kode Anda cocok dengan [contoh perhitungan](#4-tanda-tangan-request).

## 10. Contoh kode

Setiap contoh berisi pemanggil API dan pemeriksa callback, tanpa pustaka tambahan.

### Node.js (18 ke atas)

```js
// aggregator.mjs
import crypto from "node:crypto";

const { BASE_URL, API_KEY, HMAC_SECRET, CALLBACK_SECRET } = process.env;

export async function call(method, target, body, idempotencyKey) {
  const raw = body === undefined ? "" : JSON.stringify(body);
  const ts = String(Math.floor(Date.now() / 1000));
  const nonce = crypto.randomUUID();
  const bodyHash = crypto.createHash("sha256").update(raw).digest("hex");
  const signature = crypto
    .createHmac("sha256", HMAC_SECRET)
    .update([method, target.split("?")[0], ts, nonce, bodyHash].join(":"))
    .digest("hex");

  const headers = {
    "X-API-Key": API_KEY,
    "X-Timestamp": ts,
    "X-Nonce": nonce,
    "X-Signature": signature,
  };
  if (raw) headers["Content-Type"] = "application/json";
  if (idempotencyKey) headers["Idempotency-Key"] = idempotencyKey;

  const res = await fetch(BASE_URL + target, {
    method,
    headers,
    body: raw || undefined,
    signal: AbortSignal.timeout(30_000),
  });
  const json = await res.json();
  if (!res.ok) {
    throw Object.assign(new Error(json.error.message), { status: res.status, ...json.error });
  }
  return json;
}

// rawBody: Buffer berisi body asli. Di Express: express.raw({ type: "application/json" }).
// headers: nama header huruf kecil, seperti req.headers.
export function verifyCallback(headers, rawBody) {
  const ts = headers["x-callback-timestamp"] ?? "";
  const given = Buffer.from(headers["x-callback-signature"] ?? "", "hex");
  const expected = crypto
    .createHmac("sha256", CALLBACK_SECRET)
    .update(`${ts}.`)
    .update(rawBody)
    .digest();
  const fresh = Math.abs(Date.now() / 1000 - Number(ts)) <= 300;
  return fresh && given.length === expected.length && crypto.timingSafeEqual(given, expected);
}
```

```js
import { call } from "./aggregator.mjs";

const payment = await call(
  "POST",
  "/v1/payments",
  { order_id: "INV-1002", amount: 150000, channel: "QRIS" },
  "bayar-INV-1002-1", // simpan di database Anda sebelum mengirim
);
console.log(payment.id, payment.status, payment.payment_code ?? payment.payment_url);
```

### PHP (8 ke atas)

```php
<?php
// aggregator.php

function aggregator_call(string $method, string $target, ?array $body = null, ?string $idempotencyKey = null): array
{
    $raw = $body === null ? '' : json_encode($body, JSON_THROW_ON_ERROR);
    $ts = (string) time();
    $nonce = bin2hex(random_bytes(16));
    $path = explode('?', $target)[0];
    $signature = hash_hmac(
        'sha256',
        implode(':', [$method, $path, $ts, $nonce, hash('sha256', $raw)]),
        getenv('HMAC_SECRET')
    );

    $headers = [
        'X-API-Key: ' . getenv('API_KEY'),
        'X-Timestamp: ' . $ts,
        'X-Nonce: ' . $nonce,
        'X-Signature: ' . $signature,
    ];
    if ($idempotencyKey !== null) {
        $headers[] = 'Idempotency-Key: ' . $idempotencyKey;
    }

    $ch = curl_init(getenv('BASE_URL') . $target);
    $options = [
        CURLOPT_CUSTOMREQUEST => $method,
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT => 30,
    ];
    if ($raw !== '') {
        $headers[] = 'Content-Type: application/json';
        $options[CURLOPT_POSTFIELDS] = $raw;
    }
    curl_setopt_array($ch, $options + [CURLOPT_HTTPHEADER => $headers]);
    $response = curl_exec($ch);
    if ($response === false) {
        // Hasilnya belum diketahui: ulangi dengan Idempotency-Key yang sama.
        throw new RuntimeException('Koneksi gagal: ' . curl_error($ch));
    }
    return [
        'status' => curl_getinfo($ch, CURLINFO_RESPONSE_CODE),
        'body' => json_decode($response, true, 512, JSON_THROW_ON_ERROR),
    ];
}

// $rawBody: hasil file_get_contents('php://input').
function aggregator_verify_callback(string $timestamp, string $signature, string $rawBody): bool
{
    $expected = hash_hmac('sha256', $timestamp . '.' . $rawBody, getenv('CALLBACK_SECRET'));
    return abs(time() - (int) $timestamp) <= 300 && hash_equals($expected, $signature);
}
```

```php
<?php
// callback.php
require __DIR__ . '/aggregator.php';

$raw = file_get_contents('php://input');
if (!aggregator_verify_callback(
    $_SERVER['HTTP_X_CALLBACK_TIMESTAMP'] ?? '',
    $_SERVER['HTTP_X_CALLBACK_SIGNATURE'] ?? '',
    $raw
)) {
    http_response_code(401);
    exit;
}

$event = json_decode($raw, true);
if ($event['type'] === 'PAYMENT' && $event['data']['status'] === 'SUCCESS') {
    // Cocokkan order_id dan amount, lalu tandai lunas satu kali saja.
}
http_response_code(200);
```

## 11. Checklist sebelum live

- [ ] Kedua secret hanya ada di server, tidak di aplikasi, halaman web, atau repositori.
- [ ] Jam server tersinkron (NTP).
- [ ] `Idempotency-Key` disimpan sebelum request dikirim, dan dipakai lagi saat mengulang.
- [ ] `id` pembayaran disimpan bersama pesanan.
- [ ] Timeout HTTP minimal 30 detik.
- [ ] Ketiga bentuk instruksi bisa ditampilkan: QR, nomor VA, dan halaman pembayaran.
- [ ] `PENDING_AMBIGUOUS` tidak ditampilkan sebagai pembayaran yang siap dibayar.
- [ ] Callback dengan tanda tangan salah ditolak.
- [ ] Callback yang sama dua kali tidak memproses pesanan dua kali.
- [ ] Nominal callback dicocokkan dengan pesanan.
- [ ] Ada proses berkala yang mengecek pembayaran `PENDING` yang sudah melewati `expires_at`.
- [ ] `request_id` ikut dicatat di log.
