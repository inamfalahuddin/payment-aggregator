# Dashboard monitoring (embedded)

Dashboard monitoring untuk payment aggregator. Dashboard berupa HTML, CSS, dan ES module biasa,
disajikan langsung oleh server Go (`/dashboard`) dari file yang di-embed ke binary.
Tidak ada build step dan tidak ada server terpisah.

## Membuka

Jalankan API seperti biasa, lalu buka:

```
http://localhost:<API_HOST_PORT>/dashboard/
```

`API_HOST_PORT` ada di `.env` (default 8080; di mesin ini 8081 karena 8080 dipakai asynqmon).

## Halaman

| Halaman | Isi | Sumber data |
|---|---|---|
| Monitoring | KPI transaksi dan ringkasan per channel, plus panel broker NATS (pesan, stream, consumer, outbox) | `GET /v1/admin/transactions/summary`, `GET /metrics` |
| Transaksi | dua tab. Incoming dari `transaction.inbound` (filter paid_at, status, vendor, cari). Outgoing dari `transaction.outbound` (filter status, vendor) | `GET /v1/admin/transactions`, `GET /v1/admin/outbound` |
| Log request | daftar request HTTP, klik baris untuk header dan body | `GET /v1/admin/logs[/{id}]` |
| Vendor | circuit & routing per vendor, paksa buka / reset | `GET /v1/admin/vendors/health`, `POST /v1/{vendor}/circuit` |
| Channel | daftar channel, editor urutan vendor (prioritas), simpan / hapus | `GET/PUT/DELETE /v1/admin/channels[/{code}]` |

`#/ikhtisar` dan `#/broker` tetap membuka halaman Monitoring.

Endpoint `/v1/admin/*` memakai pembatasan IP internal dan header `X-Admin-Role`.
Isi peran di kanan atas dashboard (default `ADMIN`).

## Struktur

```
web/
  embed.go              // go:embed + Handler untuk /dashboard
  web_test.go           // tes handler (Go)
  dashboard/
    index.html, app.css
    js/                 // prometheus.js, derive.js, chart.js, monitor.js, api.js, app.js
    js/pages/           // overview.js, broker.js, vendor.js, channel.js
  tests/                // tes unit modul JS (node:test, tanpa dependensi)
```

Menjalankan tes JS (Node 18+, tanpa npm install):

```bash
cd web
npm test
```

Setelah mengubah file di `dashboard/`, build ulang binary Go agar file baru ter-embed.
