// Transaksi, dua tab:
//   Incoming → GET /v1/admin/transactions (transaction.inbound)
//   Outgoing → GET /v1/admin/outbound     (transaction.outbound: SETTLEMENT dan DISBURSE)
import { esc, money, when } from '../format.js';
import { adminGet, adminPost, listChannels, vendorHealth } from '../api.js';
import { createCursorList } from '../table.js';
import { openDialog, openInfoDialog } from '../dialog.js';

const PAGE = 25;
const SEARCH_MS = 400;
const STATUS_CLASS = {
  SUCCESS: 'good',
  PENDING: 'warning',
  PENDING_AMBIGUOUS: 'warning',
  PROCESSING: 'warning',
  FAILED: 'critical',
  EXPIRED: 'critical',
  CANCELLED: 'muted',
  REFUNDED: 'muted',
  PARTIALLY_REFUNDED: 'muted',
};
const WINDOW_OPTIONS = `
  <option value="1h">1 jam</option><option value="24h" selected>24 jam</option>
  <option value="7d">7 hari</option><option value="30d">30 hari</option>`;
const STATUS_IN_OPTIONS = `
  <option value="">Semua status</option><option>SUCCESS</option><option>PENDING</option>
  <option>PENDING_AMBIGUOUS</option><option>FAILED</option><option>EXPIRED</option>
  <option>CANCELLED</option><option>REFUNDED</option><option>PARTIALLY_REFUNDED</option>`;
const STATUS_OUT_OPTIONS = `
  <option value="">Semua status</option><option>PENDING</option><option>PROCESSING</option>
  <option>SUCCESS</option><option>FAILED</option><option>PENDING_AMBIGUOUS</option>`;

const badge = (s) => `<span class="badge ${STATUS_CLASS[s] ?? ''}">${esc(s)}</span>`;
// ID dengan tombol salin. Klik ditangani di handler tabel (lihat wiring incoming).
const copyCell = (id) => `<code>${esc(id)}</code> <button type="button" class="copy-btn" data-copy="${esc(id)}" title="Salin ID" aria-label="Salin ID transaksi">⧉</button>`;

// Tombol aksi operator. Yang muncul ditentukan status transaksi. Server tetap memeriksa transisinya.
const actionCell = (r) => {
  const remaining = r.amount - r.refunded_amount;
  const buttons = [];
  if (r.status === 'PENDING') {
    buttons.push(`<button type="button" class="secondary" data-action="cancel" data-id="${esc(r.id)}">Cancel QR</button>`);
  }
  if ((r.status === 'SUCCESS' || r.status === 'PARTIALLY_REFUNDED') && remaining > 0) {
    buttons.push(`<button type="button" class="secondary" data-action="refund" data-id="${esc(r.id)}" data-remaining="${remaining}">Refund</button>`);
  }
  return buttons.join(' ') || '—';
};

// Isi dialog konfirmasi untuk tiap aksi. Setiap aksi dikirim ke endpoint admin yang sama dengan merchant.
const ACTIONS = {
  cancel: {
    dialog: () => ({
      title: 'Cancel QR (expire)?',
      message: 'QR di vendor akan dikedaluwarsakan. Pelanggan tidak bisa membayar lewat QR ini lagi.',
      confirmLabel: 'Ya, cancel QR',
      danger: true,
    }),
    path: (id) => `/transactions/${id}/cancel`,
  },
  refund: {
    dialog: (remaining) => ({
      title: 'Refund transaksi?',
      message: 'Dana dikembalikan ke pelanggan lewat vendor. Aksi ini tidak bisa dibatalkan.',
      confirmLabel: 'Ya, refund',
      danger: true,
      fields: [
        { name: 'amount', label: 'Jumlah refund (IDR)', type: 'number', value: remaining, min: 1, max: remaining, required: true },
        { name: 'reason', label: 'Alasan (opsional)', value: '' },
      ],
    }),
    path: (id) => `/transactions/${id}/refund`,
    body: (v) => ({ amount: v.amount, reason: v.reason }),
  },
};

let root = null;
let inc = null;
let out = null;
let outLoaded = false;
let searchTimer = null;
let refreshTimer = null;

// Tabel dimuat ulang berkala, supaya status dan callback yang berubah langsung terlihat
// tanpa menekan muat ulang. Halaman dan filter yang sedang dipakai tetap.
const REFRESH_MS = 5000;

function refreshActive() {
  if (!root || document.hidden) return;
  if (root.querySelector('#panel-out').hidden) inc.load();
  else out.load();
}

export function render(r) {
  root = r;
  outLoaded = false;
  root.innerHTML = `
    <nav class="tabs" role="tablist" aria-label="Jenis transaksi">
      <button type="button" role="tab" data-tab="in" aria-selected="true">Incoming</button>
      <button type="button" role="tab" data-tab="out" aria-selected="false">Outgoing</button>
    </nav>

    <section id="panel-in" role="tabpanel">
      <section class="toolbar">
        <label>Rentang <select id="in-window">${WINDOW_OPTIONS}</select></label>
        <label>Paid dari <input type="date" id="in-paid-from" title="Filter paid_at. Kosongkan untuk memakai Rentang"></label>
        <label>Paid sampai <input type="date" id="in-paid-to" title="Filter paid_at, inklusif"></label>
        <label>Cari <input type="search" id="in-q" placeholder="Order ID, ID transaksi, ref vendor" size="28"></label>
        <label>Channel <select id="in-channel"><option value="">Semua channel</option></select></label>
        <label>Vendor <select id="in-vendor"><option value="">Semua vendor</option></select></label>
        <label>Status <select id="in-status">${STATUS_IN_OPTIONS}</select></label>
        <button class="secondary" type="button" id="in-reset">Reset</button>
        <button class="secondary" type="button" id="in-reload">Muat ulang</button>
      </section>
      <section class="card">
        <header><h2>Incoming</h2></header>
        <p class="msg error" id="in-msg"></p>
        <div id="in-table"></div>
        <nav class="pagination" id="in-pager"></nav>
      </section>
    </section>

    <section id="panel-out" role="tabpanel" hidden>
      <section class="toolbar">
        <label>Rentang <select id="out-window">${WINDOW_OPTIONS}</select></label>
        <label>Vendor <select id="out-vendor"><option value="">Semua vendor</option></select></label>
        <label>Status <select id="out-status">${STATUS_OUT_OPTIONS}</select></label>
        <button class="secondary" type="button" id="out-reset">Reset</button>
        <button class="secondary" type="button" id="out-reload">Muat ulang</button>
      </section>
      <section class="card">
        <header><h2>Outgoing</h2></header>
        <p class="msg error" id="out-msg"></p>
        <div id="out-table"></div>
        <nav class="pagination" id="out-pager"></nav>
      </section>
    </section>`;

  const $ = (id) => root.querySelector(`#${id}`);

  inc = createCursorList({
    table: $('in-table'),
    pager: $('in-pager'),
    msg: $('in-msg'),
    empty: 'Tidak ada transaksi',
    rowId: (r) => r.id,
    columns: [
      { label: 'Dibuat', html: (r) => when(r.created_at) },
      { label: 'Order ID', key: 'order_id' },
      { label: 'ID transaksi', muted: true, html: (r) => copyCell(r.id) },
      { label: 'Channel', key: 'channel' },
      { label: 'Vendor', key: 'vendor_code' },
      { label: 'Ref vendor', key: 'vendor_ref_id', muted: true },
      { label: 'Jumlah', num: true, html: (r) => money(r.amount) },
      { label: 'Fee', num: true, html: (r) => money(r.fee_amount) },
      { label: 'Status', html: (r) => callsBtn(r) },
      { label: 'Dibayar', html: (r) => when(r.paid_at) },
      { label: 'Settled', html: (r) => when(r.settled_at) },
      { label: 'Settle task', key: 'settled_task_id', muted: true },
      { label: 'Aksi', html: (r) => actionCell(r) },
    ],
    fetchPage: async (cursor) => {
      const res = await adminGet('/transactions', {
        window: $('in-window').value,
        paid_from: $('in-paid-from').value,
        paid_to: $('in-paid-to').value,
        q: $('in-q').value.trim(),
        channel: $('in-channel').value,
        vendor: $('in-vendor').value,
        status: $('in-status').value,
        limit: PAGE,
        cursor,
      });
      return { items: res.data, next: res.next_cursor };
    },
  });

  out = createCursorList({
    table: $('out-table'),
    pager: $('out-pager'),
    msg: $('out-msg'),
    empty: 'Tidak ada settlement atau disbursement',
    rowId: (r) => r.id,
    columns: [
      { label: 'Dibuat', html: (r) => when(r.created_at) },
      { label: 'Tipe', key: 'type' },
      { label: 'Periode', html: (r) => (r.period_date ? esc(r.period_date.slice(0, 10)) : '—') },
      { label: 'Merchant', key: 'merchant_id', muted: true },
      { label: 'Vendor', key: 'vendor_code' },
      { label: 'Bank', key: 'destination_bank_code' },
      { label: 'Gross', num: true, html: (r) => money(r.gross_amount) },
      { label: 'Fee', num: true, html: (r) => money(r.fee_amount) },
      { label: 'Net', num: true, html: (r) => money(r.net_amount) },
      { label: 'Status', html: (r) => badge(r.status) },
      { label: 'Percobaan', num: true, html: (r) => String(r.attempt ?? 0) },
      { label: 'Ref vendor', key: 'vendor_ref_id', muted: true },
      { label: 'Error terakhir', key: 'last_error', muted: true },
    ],
    fetchPage: async (cursor) => {
      const res = await adminGet('/outbound', {
        window: $('out-window').value,
        vendor: $('out-vendor').value,
        status: $('out-status').value,
        limit: PAGE,
        cursor,
      });
      return { items: res.data, next: res.next_cursor };
    },
  });

  // Tab
  for (const t of root.querySelectorAll('[role="tab"]')) {
    t.addEventListener('click', () => showTab(t.dataset.tab));
  }

  // Incoming: filter langsung memuat ulang, pencarian ditunda sebentar
  for (const id of ['in-window', 'in-paid-from', 'in-paid-to', 'in-channel', 'in-vendor', 'in-status']) {
    $(id).addEventListener('change', () => inc.reset());
  }
  $('in-q').addEventListener('input', () => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => inc.reset(), SEARCH_MS);
  });
  $('in-reload').addEventListener('click', () => inc.reload());
  $('in-reset').addEventListener('click', () => {
    clearTimeout(searchTimer);
    setValues($, { 'in-window': '24h', 'in-paid-from': '', 'in-paid-to': '', 'in-q': '', 'in-channel': '', 'in-vendor': '', 'in-status': '' });
    inc.reset();
  });
  $('in-table').addEventListener('click', (e) => {
    const copy = e.target.closest('button[data-copy]');
    if (copy) {
      copyToClipboard(copy.dataset.copy, copy);
      return;
    }
    const calls = e.target.closest('button[data-vendor-calls]');
    if (calls) {
      showVendorCalls(calls.dataset.vendorCalls);
      return;
    }
    const action = e.target.closest('button[data-action]');
    if (action) runTxAction(action);
  });

  // Outgoing
  for (const id of ['out-window', 'out-vendor', 'out-status']) {
    $(id).addEventListener('change', () => out.reset());
  }
  $('out-reload').addEventListener('click', () => out.reload());
  $('out-reset').addEventListener('click', () => {
    setValues($, { 'out-window': '24h', 'out-vendor': '', 'out-status': '' });
    out.reset();
  });

  loadFilterOptions();
  inc.load();
  clearInterval(refreshTimer);
  refreshTimer = setInterval(refreshActive, REFRESH_MS);
}

// Mengisi beberapa field sekaligus: { id: nilai }.
function setValues($, values) {
  for (const [id, value] of Object.entries(values)) $(id).value = value;
}

// Menyalin teks ke clipboard, lalu menampilkan ✓ sebentar sebagai konfirmasi.
async function copyToClipboard(text, btn) {
  try {
    await navigator.clipboard.writeText(text);
    btn.textContent = '✓';
    setTimeout(() => { btn.textContent = '⧉'; }, 1200);
  } catch {
    btn.title = 'Gagal menyalin';
  }
}

// Menjalankan satu aksi operator: konfirmasi, kirim POST, lalu muat ulang daftar.
// Bila API menolak, pesan errornya tampil di dalam dialog, jadi tidak tertinggal di bawah tabel.
async function runTxAction(btn) {
  const spec = ACTIONS[btn.dataset.action];
  const id = btn.dataset.id;
  await openDialog({
    ...spec.dialog(Number(btn.dataset.remaining)),
    onConfirm: async (values) => {
      await adminPost(spec.path(id), spec.body?.(values));
      inc.reload();
    },
  });
}

// Status di tabel incoming dibungkus tombol. Klik membuka respons vendor transaksi itu.
const callsBtn = (r) => `<button type="button" class="badge-btn" data-vendor-calls="${esc(r.id)}" title="Lihat respons vendor" aria-label="Lihat respons vendor">${badge(r.status)}</button>`;

// Menampilkan setiap percobaan panggilan ke vendor: error, HTTP status, request dan respons asli.
async function showVendorCalls(txID) {
  let items = [];
  try {
    items = (await adminGet(`/transactions/${encodeURIComponent(txID)}/vendor-calls`)).data ?? [];
  } catch (err) {
    await openInfoDialog({ title: 'Respons vendor', html: `<p class="msg error">Gagal memuat: ${esc(err.message)}</p>` });
    return;
  }
  await openInfoDialog({ title: `Respons vendor · ${txID.slice(0, 8)}`, html: vendorCallsHtml(items) });
}

// Body JSON ditampilkan rapi. Teks lain dibiarkan apa adanya.
function prettyBody(text) {
  if (!text) return '— kosong —';
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

function vendorCallsHtml(items) {
  if (items.length === 0) return '<p class="muted">Belum ada panggilan ke vendor untuk transaksi ini.</p>';
  return items.map((c) => {
    const http = c.http_status ? `HTTP ${c.http_status}` : 'tanpa respons HTTP';
    const retry = c.retryable ? 'bisa dicoba ulang' : 'tidak bisa dicoba ulang';
    const ref = c.vendor_ref_id ? ` · ref ${esc(c.vendor_ref_id)}` : '';
    return `
      <section class="call">
        <h4>#${esc(c.attempt)} · ${esc(c.operation)} · ${esc(c.vendor)} · ${badge(c.status)} · ${esc(http)}</h4>
        <p class="muted small">${esc(when(c.created_at))} · ${esc(Math.round(c.latency_ms))} ms · ${retry}${ref}</p>
        ${c.error_message ? `<p class="msg error"><strong>Error:</strong> ${esc(c.error_message)}</p>` : ''}
        <h5>Request</h5>
        <pre>${esc(`${c.request_method} ${c.request_url}\n\n${prettyBody(c.request_body)}`)}</pre>
        <h5>Respons vendor</h5>
        <pre>${esc(c.response_body ? prettyBody(c.response_body) : '— tidak ada respons —')}</pre>
        <details><summary class="small">cURL</summary><pre>${esc(c.curl_command || '—')}</pre></details>
      </section>`;
  }).join('');
}

function showTab(name) {
  for (const t of root.querySelectorAll('[role="tab"]')) {
    t.setAttribute('aria-selected', String(t.dataset.tab === name));
  }
  root.querySelector('#panel-in').hidden = name !== 'in';
  root.querySelector('#panel-out').hidden = name !== 'out';
  // Outgoing dimuat saat tab pertama kali dibuka
  if (name === 'out' && !outLoaded) {
    outLoaded = true;
    out.load();
  }
}

function addOptions(select, values) {
  for (const v of values) {
    const o = document.createElement('option');
    o.value = v;
    o.textContent = v;
    select.append(o);
  }
}

async function loadFilterOptions() {
  const msg = root.querySelector('#in-msg');
  try {
    const channels = await listChannels();
    addOptions(root.querySelector('#in-channel'), channels.map((c) => c.code));
  } catch (err) {
    msg.textContent = `Daftar channel gagal dimuat: ${err.message}`;
  }
  try {
    const vendors = [...new Set((await vendorHealth()).map((v) => v.vendor))];
    addOptions(root.querySelector('#in-vendor'), vendors);
    addOptions(root.querySelector('#out-vendor'), vendors);
  } catch (err) {
    msg.textContent = `Daftar vendor gagal dimuat: ${err.message}`;
  }
}

export function destroy() {
  clearTimeout(searchTimer);
  clearInterval(refreshTimer);
  refreshTimer = null;
  root = null;
  inc = null;
  out = null;
}
