# QRIS Simulator untuk Uji Callback Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Menyediakan halaman simulator di browser yang menampilkan QR DOKU QRIS mock, lalu tombol "Bayar" yang membuat transaksi berubah menjadi sukses sehingga alur callback ke merchant bisa diuji tanpa scan QR sungguhan.

**Architecture:** Mock DOKU (`internal/mock/doku`, `cmd/mock-doku`) sudah punya endpoint `POST /__mock/qris/{ref}/pay` dan `/fail`. Rencana ini menambahkan tiga hal di atasnya: endpoint daftar transaksi, endpoint gambar QR, dan satu halaman HTML statis yang di-embed ke binary mock. Tidak ada service atau container baru. Halaman dilayani di `/__mock/simulator`. Callback ke merchant tetap dipicu oleh worker (reconciliation) seperti biasa, jadi simulator hanya mengubah status di sisi DOKU mock.

**Tech Stack:** Go 1.23 (stdlib `net/http`, `embed`, `encoding/json`), `github.com/skip2/go-qrcode` untuk PNG QR (pure Go), HTML/JS vanilla tanpa framework, Docker Compose (`make up-mock`).

**Spec:** Tidak ada spec terpisah. Acuan: [docs/reports/2026-12-20-doku-qris.md](../../reports/2026-12-20-doku-qris.md) (bagian mock DOKU QRIS) dan permintaan langsung: "buatkan QRIS simulator untuk testing callback, seolah bisa bayar".

## Global Constraints

- Mock hanya untuk development: `cmd/mock-doku` menolak jalan saat `APP_ENV=production` (sudah ada, jangan dilemahkan).
- Endpoint `/__mock/*` tidak punya autentikasi; container hanya di-bind ke `127.0.0.1` (`docker-compose.mock.yml`). Jangan ubah binding itu.
- Data mock in-memory; hilang saat restart. Itu diterima.
- Tidak mengubah kode aplikasi utama (`internal/service`, `internal/adapter`). Simulator hanya menyentuh `internal/mock/doku`, `cmd/mock-doku`, dokumentasi, dan Makefile.
- Pesan UI dan dokumentasi dalam bahasa Indonesia, sesuai dokumen lain di repo.

---

## File Structure

- Modify: `internal/mock/doku/server.go` — tambah field/metode untuk daftar transaksi (lock sudah ada di `Server`).
- Modify: `internal/mock/doku/control.go` — route `GET /__mock/qris`, `GET /__mock/qris/{ref}/qr.png`, `GET /__mock/simulator`.
- Create: `internal/mock/doku/simulator.go` — `go:embed` untuk halaman HTML dan handler penyajiannya.
- Create: `internal/mock/doku/simulator.html` — halaman simulator (satu file, CSS dan JS inline).
- Create: `internal/mock/doku/simulator_test.go` — tes untuk list, QR PNG, dan halaman.
- Modify: `go.mod`, `go.sum` — tambah `github.com/skip2/go-qrcode`.
- Modify: `README.md` — bagian simulator di bagian "Mock DOKU QRIS".
- Modify: `Makefile` — target `simulator` yang hanya membuka URL (opsional, Task 5).

Tanggung jawab: `server.go` menyimpan state; `control.go` mendaftarkan route; `simulator.go` + `simulator.html` hanya urusan tampilan. Tidak ada logika bisnis di HTML.

---

### Task 1: Endpoint daftar transaksi mock

**Files:**
- Modify: `internal/mock/doku/control.go`
- Test: `internal/mock/doku/simulator_test.go`

**Interfaces:**
- Consumes: `Server.txs map[string]*transaction`, `Server.mu sync.Mutex`, `Server.cfg.MerchantID`, `writeJSON` (sudah ada di package).
- Produces: `GET /__mock/qris` → `200 []transaction` (urut `expiresAt` menurun? tidak; urut `PartnerReferenceNo` agar stabil). Field JSON sama dengan `transaction` yang sudah ada.

- [ ] **Step 1: Tulis tes yang gagal**

Buat `internal/mock/doku/simulator_test.go`. Pakai helper yang sudah ada di `helper_test.go` untuk membuat server dan satu transaksi (lihat `adapter_test.go` untuk pola `httptest.NewServer`). Tes:

```go
func TestListQRIS(t *testing.T) {
	srv, s := newTestServer(t) // helper sama dengan adapter_test.go
	createQR(t, s, "TX-A")     // helper: generate QR lewat handler yang ada
	createQR(t, s, "TX-B")

	resp, err := http.Get(srv.URL + "/__mock/qris")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var got []transaction
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].PartnerReferenceNo != "TX-A" || got[1].PartnerReferenceNo != "TX-B" {
		t.Fatalf("got %+v, want TX-A then TX-B", got)
	}
}
```

Catatan: `newTestServer` dan `createQR` belum tentu ada dengan nama itu. Sebelum menulis tes, buka `helper_test.go` dan `adapter_test.go` lalu pakai nama helper yang ada. Jika belum ada helper untuk membuat QR, pakai pola yang sama dengan `generate_test.go`.

- [ ] **Step 2: Jalankan tes, pastikan gagal**

Run: `go test ./internal/mock/doku/ -run TestListQRIS -v`
Expected: FAIL, route `/__mock/qris` belum ada (status 404 atau 405).

- [ ] **Step 3: Implementasi minimal**

Di `control.go`, di dalam `controlRoutes()` tambahkan:

```go
s.mux.HandleFunc("GET /__mock/qris", s.listQRIS)
```

Dan tambahkan fungsi di `control.go`:

```go
// listQRIS returns every transaction the mock holds for the configured merchant,
// ordered by partnerReferenceNo so the simulator's list does not jump around.
func (s *Server) listQRIS(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]transaction, 0, len(s.txs))
	for _, tx := range s.txs {
		if tx.MerchantID == s.cfg.MerchantID {
			out = append(out, *tx)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PartnerReferenceNo < out[j].PartnerReferenceNo })
	writeJSON(w, http.StatusOK, out)
}
```

Perhatian: struct `transaction` di `server.go` belum punya field `MerchantID`. Cek dulu bagaimana `find(merchantID, ...)` mencocokkan merchant (`query.go:36`). Jika merchant tidak disimpan di transaksi, hapus filter `MerchantID` dan cukup kembalikan semua transaksi. Mock hanya punya satu merchant. Tambahkan import `"sort"`.

- [ ] **Step 4: Jalankan tes, pastikan lulus**

Run: `go test ./internal/mock/doku/ -run TestListQRIS -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/mock/doku/control.go internal/mock/doku/simulator_test.go
git commit -m "feat(mock-doku): list QRIS transactions for the simulator"
```

---

### Task 2: Gambar QR dari `qrContent`

**Files:**
- Modify: `go.mod`, `go.sum`
- Modify: `internal/mock/doku/control.go`
- Test: `internal/mock/doku/simulator_test.go`

**Interfaces:**
- Consumes: `transaction.QRContent string` (string QRIS hasil `buildQRContent`), `Server.find`.
- Produces: `GET /__mock/qris/{ref}/qr.png` → `200 image/png`, `404` jika ref tidak dikenal.

- [ ] **Step 1: Tambah dependensi**

Run: `go get github.com/skip2/go-qrcode@latest && go mod tidy`
Expected: `go.mod` mendapat baris `github.com/skip2/go-qrcode`.

- [ ] **Step 2: Tulis tes yang gagal**

Tambahkan ke `simulator_test.go`:

```go
func TestQRPNG(t *testing.T) {
	srv, s := newTestServer(t)
	createQR(t, s, "TX-PNG")

	resp, err := http.Get(srv.URL + "/__mock/qris/TX-PNG/qr.png")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", ct)
	}
	sig := make([]byte, 8)
	if _, err := io.ReadFull(resp.Body, sig); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sig, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("body is not a PNG")
	}
}
```

- [ ] **Step 3: Jalankan tes, pastikan gagal**

Run: `go test ./internal/mock/doku/ -run TestQRPNG -v`
Expected: FAIL, route belum ada.

- [ ] **Step 4: Implementasi**

Di `controlRoutes()`:

```go
s.mux.HandleFunc("GET /__mock/qris/{ref}/qr.png", s.qrPNG)
```

Di `control.go`:

```go
// qrPNG renders the QRIS string of one transaction, so the simulator can show
// the same code a customer would scan.
func (s *Server) qrPNG(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	tx := s.find(s.cfg.MerchantID, r.PathValue("ref"), "", s.cfg.Now())
	var content string
	if tx != nil {
		content = tx.QRContent
	}
	s.mu.Unlock()
	if tx == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown partnerReferenceNo"})
		return
	}
	png, err := qrcode.Encode(content, qrcode.Medium, 320)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}
```

Tambahkan import `qrcode "github.com/skip2/go-qrcode"`.

- [ ] **Step 5: Jalankan tes, pastikan lulus**

Run: `go test ./internal/mock/doku/ -run TestQRPNG -v`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add go.mod go.sum internal/mock/doku/control.go internal/mock/doku/simulator_test.go
git commit -m "feat(mock-doku): serve QRIS code as PNG for the simulator"
```

---

### Task 3: Halaman simulator

**Files:**
- Create: `internal/mock/doku/simulator.html`
- Create: `internal/mock/doku/simulator.go`
- Modify: `internal/mock/doku/control.go`
- Test: `internal/mock/doku/simulator_test.go`

**Interfaces:**
- Consumes: `GET /__mock/qris` (Task 1), `GET /__mock/qris/{ref}/qr.png` (Task 2), `POST /__mock/qris/{ref}/pay` dan `/fail` (sudah ada).
- Produces: `GET /__mock/simulator` → `200 text/html; charset=utf-8`.

- [ ] **Step 1: Tulis tes yang gagal**

```go
func TestSimulatorPage(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, err := http.Get(srv.URL + "/__mock/simulator")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}
	body, _ := io.ReadAll(resp.Body)
	if !bytes.Contains(body, []byte("/__mock/qris")) {
		t.Fatal("page does not call the mock list endpoint")
	}
}
```

- [ ] **Step 2: Jalankan tes, pastikan gagal**

Run: `go test ./internal/mock/doku/ -run TestSimulatorPage -v`
Expected: FAIL, route belum ada.

- [ ] **Step 3: Buat `simulator.go`**

```go
package doku

import (
	_ "embed"
	"net/http"
)

// simulatorHTML is the customer-side screen: it lists QRIS codes, shows each one,
// and lets the developer pay or fail it. It only calls the /__mock endpoints.
//
//go:embed simulator.html
var simulatorHTML []byte

func (s *Server) simulatorPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(simulatorHTML)
}
```

Di `controlRoutes()` tambahkan:

```go
s.mux.HandleFunc("GET /__mock/simulator", s.simulatorPage)
```

- [ ] **Step 4: Buat `simulator.html`**

Halaman satu file, tanpa CDN (karena container lokal mungkin tanpa internet). Perilaku yang harus ada:

- Polling `GET /__mock/qris` tiap 2 detik dan render tabel: `partnerReferenceNo`, `amount.value`, `latestTransactionStatus`, `expiresAt`.
- Klik baris menampilkan panel: `<img src="/__mock/qris/{ref}/qr.png">` dan dua tombol.
- Tombol **Bayar** → `fetch(POST /__mock/qris/{ref}/pay)`. Tombol **Gagal** → `POST .../fail`.
- Jika respons 409, tampilkan pesan dari body (`transaction is SUCCESS` dsb.) dan jangan crash.
- Status ditampilkan dengan warna sederhana: PENDING kuning, SUCCESS hijau, FAILED merah.
- Tampilkan catatan di atas halaman: "Callback ke merchant dikirim worker setelah status berubah. Tunggu sesuai interval reconciliation."

Kode status ada di `contract.go` (`statusPending`, `statusSuccess`, `statusFailed`, `statusDesc`). Nilai string-nya harus sama persis dengan yang dikembalikan server. Cek `contract.go` sebelum menulis JS.

Contoh kerangka JS (lengkapi sesuai kebutuhan):

```html
<script>
const rows = document.getElementById("rows");
let selected = null;
async function load() {
  const res = await fetch("/__mock/qris", { cache: "no-store" });
  const list = await res.json();
  rows.innerHTML = "";
  for (const tx of list) {
    const tr = document.createElement("tr");
    tr.textContent = [tx.partnerReferenceNo, tx.amount.value, tx.latestTransactionStatus].join(" | ");
    tr.onclick = () => select(tx.partnerReferenceNo);
    rows.appendChild(tr);
  }
}
async function act(ref, action) {
  const res = await fetch(`/__mock/qris/${encodeURIComponent(ref)}/${action}`, { method: "POST" });
  const body = await res.json().catch(() => ({}));
  show(res.ok ? "Berhasil" : (body.error || "Gagal: " + res.status));
  load();
}
setInterval(load, 2000);
load();
</script>
```

Bagian `select`, `show`, render QR, dan pewarnaan status tetap perlu ditulis.

- [ ] **Step 5: Jalankan tes, pastikan lulus**

Run: `go test ./internal/mock/doku/ -run TestSimulatorPage -v`
Expected: PASS

- [ ] **Step 6: Cek manual di browser**

Run: `go run ./cmd/mock-doku` (butuh `.mock/doku/doku_qris_public.pem`; buat dengan `make mock-keys` jika belum ada), lalu buka `http://127.0.0.1:8090/__mock/simulator`. Buat satu QR lewat curl ke endpoint generate, atau lewat API aggregator, lalu pastikan baris muncul, QR tampil, dan tombol Bayar mengubah status ke SUCCESS.

- [ ] **Step 7: Commit**

```bash
git add internal/mock/doku/simulator.go internal/mock/doku/simulator.html internal/mock/doku/control.go internal/mock/doku/simulator_test.go
git commit -m "feat(mock-doku): add browser simulator to pay QRIS codes"
```

---

### Task 4: Verifikasi end-to-end sampai callback merchant

**Files:**
- Tidak ada perubahan kode yang direncanakan. Jika langkah ini menemukan bug, perbaikan dicatat sebagai task tambahan.

**Interfaces:**
- Consumes: seluruh stack (`make up-mock`), API merchant (`POST /api/v1/payments`, dengan header yang sesuai di `docs/merchant-integration.md`), `GET /api/v1/admin/transactions/:id/callbacks` atau tabel callback di dashboard.

- [ ] **Step 1: Jalankan stack**

Run: `make up-mock`
Expected: container `mock-doku`, `api`, `worker` berjalan. Cek `curl -s localhost:8090/__mock/health` → `{"status":"ok"}`.

- [ ] **Step 2: Buat transaksi QRIS lewat API aggregator**

Ikuti contoh request di `docs/merchant-integration.md` (bagian pembuatan pembayaran, channel `QRIS`). Catat `id` transaksi dari respons.

- [ ] **Step 3: Bayar lewat simulator**

Buka `http://127.0.0.1:8090/__mock/simulator`, pilih transaksi, klik **Bayar**. Expected: `curl -s localhost:8090/__mock/qris/{ref}` → `latestTransactionStatus` = `00`/SUCCESS.

- [ ] **Step 4: Tunggu worker, cek status aggregator**

Run: `curl -s -H "<header admin>" localhost:8080/api/v1/admin/transactions/{id}`
Expected: status `SUCCESS` setelah satu siklus reconciliation. Catat berapa lama, dan bandingkan dengan interval di `.config.toml`. Jika tidak ada endpoint admin untuk satu transaksi, pakai daftar `GET /api/v1/admin/transactions` lalu filter `id`.

- [ ] **Step 5: Cek callback merchant terkirim**

Expected: ada baris callback outbound untuk transaksi itu (`GET /api/v1/admin/transactions/{id}/callbacks`, atau `GET /api/v1/admin/outbound`). Status callback harus terkirim (atau tercatat gagal dengan alasan jelas, misalnya merchant belum punya webhook secret, lihat risiko di laporan).

- [ ] **Step 6: Uji juga jalur gagal**

Buat transaksi baru, klik **Gagal**, ulangi Step 4 dan 5. Expected: status `FAILED`, callback berisi status gagal.

- [ ] **Step 7: Catat hasil**

Tulis hasil di bagian akhir laporan atau di komentar PR, termasuk waktu tunggu sampai callback muncul. Jika callback tidak pernah muncul, catat langkah mana yang gagal, jangan langsung menyimpulkan penyebabnya.

---

### Task 5: Dokumentasi dan target Makefile

**Files:**
- Modify: `README.md` (bagian "Mock DOKU QRIS", sekitar baris 254)
- Modify: `Makefile`

**Interfaces:**
- Consumes: URL `/__mock/simulator` dari Task 3.
- Produces: target `make simulator` yang mencetak URL dan, jika `xdg-open` tersedia, membukanya.

- [ ] **Step 1: Tambah bagian di README**

Di bagian "Mock DOKU QRIS", tambahkan setelah contoh `curl`:

```markdown
Simulator di browser: buka `http://127.0.0.1:8090/__mock/simulator`. Daftar semua QRIS yang dibuat aggregator muncul di sana. Pilih satu, lihat QR-nya, lalu klik **Bayar** atau **Gagal**. Callback ke merchant dikirim oleh worker setelah status berubah, jadi tunggu sebentar sampai status di aggregator ikut berubah.
```

- [ ] **Step 2: Tambah target Makefile**

Di `.PHONY`, tambahkan `simulator`. Lalu:

```makefile
# Opens the QRIS simulator of the local DOKU mock (make up-mock first).
simulator:
	@echo "Simulator QRIS: http://127.0.0.1:$${MOCK_DOKU_HOST_PORT:-8090}/__mock/simulator"
	@command -v xdg-open >/dev/null && xdg-open "http://127.0.0.1:$${MOCK_DOKU_HOST_PORT:-8090}/__mock/simulator" || true
```

Gunakan tab, bukan spasi, di awal baris resep.

- [ ] **Step 3: Verifikasi**

Run: `make simulator`
Expected: URL tercetak. Jalankan `make -n simulator` juga untuk memastikan sintaks benar.

- [ ] **Step 4: Commit**

```bash
git add README.md Makefile
git commit -m "docs: document QRIS simulator and add make simulator"
```

---

## Self-Review

**1. Spec coverage**
- "Seolah bisa bayar" → Task 3 (halaman dengan tombol Bayar, QR ditampilkan).
- "Untuk testing callback" → Task 4 (verifikasi sampai callback merchant) dan catatan bahwa callback dikirim worker.
- "Apapun bentuknya" → halaman HTML tunggal di dalam mock, tanpa service baru.
- Dokumentasi → Task 5.

**2. Placeholder scan**
- Task 1 dan 3 memakai helper test (`newTestServer`, `createQR`) yang namanya harus dicocokkan dengan `helper_test.go` sebelum menulis tes. Langkah ini sudah disebut eksplisit.
- Task 3 Step 4 memberi kerangka JS, bukan kode lengkap. Bagian `select`, `show`, render QR, dan pewarnaan belum ditulis. Ini celah yang harus diisi oleh pelaksana.
- Task 4 belum tahu bentuk header admin dan path pasti. Pelaksana harus membacanya dari `docs/merchant-integration.md` dan `internal/router/admin_routes.go`.

**3. Type consistency**
- `transaction` dan field JSON-nya (`partnerReferenceNo`, `latestTransactionStatus`, `qrContent`) dipakai konsisten dengan `server.go`.
- `MerchantID` pada `transaction` belum ada. Task 1 Step 3 menyebutnya dan meminta verifikasi. Jika tidak ada, filter dihapus.
- Route `GET /__mock/qris` dan `GET /__mock/qris/{ref}/qr.png` tidak bentrok dengan `GET /__mock/qris/{ref}`.

**Keputusan terbuka (perlu dikonfirmasi user):**
- Aggregator tidak punya webhook untuk DOKU QRIS (`internal/adapter/provider/doku/snap/qris/client.go:458`), jadi status berubah hanya lewat polling worker. Simulator memakai jalur polling apa adanya. Jika ingin notifikasi instan seperti webhook DOKU sungguhan, itu butuh fitur di aplikasi utama dan di luar rencana ini.
- Dependensi baru `github.com/skip2/go-qrcode` (dev/mock saja). Alternatif tanpa dependensi: vendor library QR JavaScript ke dalam HTML.

---

**Plan complete and saved to `docs/superpowers/plans/2026-12-21-qris-simulator.md`. Two execution options:**

**1. Subagent-Driven (recommended)**: saya dispatch subagent baru per task, dengan review di antara task.

**2. Inline Execution**: saya kerjakan task di sesi ini, dengan checkpoint untuk review.

Mana yang Anda pilih? Dan apakah dependensi `go-qrcode` boleh ditambahkan, atau Anda lebih suka library QR JavaScript yang di-vendor?
