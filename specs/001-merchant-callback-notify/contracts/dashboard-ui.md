# Contract: Dashboard UI (`web/dashboard/js/pages/transaksi.js`)

UI text in Bahasa Indonesia, matching the existing page.

## Incoming tab and Outgoing tab — table

| Column (new) | Content |
|--------------|---------|
| `Callback` | Badge from `last_callback.state`: `SENT` → "Terkirim" (success), `FAILED` → "Gagal" (danger), `PENDING`/`SENDING` → "Menunggu" (muted), null → "Belum" (muted). Badge is a button that opens the history dialog. Tooltip shows `callback_url`. |
| `Aksi` | Existing buttons + **Notify** button (`data-action="notify"`). Outgoing tab gains an `Aksi` column with only Notify. |

Notify button:
- Disabled with `title="Transaksi ini tidak punya callback URL"` when `callback_url` is empty.
- Click → `openDialog`:
  - title: "Kirim ulang callback?"
  - message: "Status terkini transaksi akan dikirim ke `<callback_url>`."
  - confirmLabel: "Ya, kirim"
- On confirm: `adminPost('/transactions/:id/notify')` (incoming) or `adminPost('/outbound/:id/notify')` (outgoing). The dialog stays busy (existing `setBusy`) so it cannot be pressed twice.
- Result shown in the dialog/info dialog:
  - `SENT` → "Callback terkirim (HTTP 200, 312 ms)".
  - `FAILED` → "Callback gagal: HTTP_503" (error text), table reloads.
  - 409 → "Callback untuk transaksi ini sedang dikirim. Coba lagi sebentar."
  - 422 → "Transaksi ini tidak punya callback URL."
- After any result the current tab reloads so the `Callback` badge updates.

## History dialog

`openInfoDialog` titled "Riwayat callback", fed by `GET …/callbacks`:
- Header line: callback URL.
- One block per notification (newest first): time, trigger (Otomatis/Manual), actor, status dilaporkan, state, attempts.
- Each attempt: no, time, HTTP status or error, duration, response body (pre, truncated, escaped with `esc`).
- Empty → "Belum ada callback yang dikirim."

## Detail

`callback_url` shown in full in the history dialog header; in the table it is only a tooltip (keeps the table narrow).
