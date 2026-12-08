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
| Ikhtisar | request/detik, error 5xx, latensi p95, failover per channel, vendor sehat, broker | `GET /metrics` (poll 5 dtk) |
| Broker | koneksi NATS, pesan tersimpan, ukuran stream, consumer, outbox menunggu | `GET /metrics` |
| Vendor | circuit & routing per vendor, paksa buka / reset | `GET /v1/admin/vendors/health`, `POST /v1/{vendor}/circuit` |
| Channel | daftar channel, editor urutan vendor (prioritas), simpan / hapus | `GET/PUT/DELETE /v1/admin/channels[/{code}]` |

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
