// transaksi.js — halaman Transaksi dengan dua tab:
//   Incoming → GET /v1/admin/transactions (transaction.inbound)
//   Outgoing → GET /v1/admin/outbound     (transaction.outbound)
// Dropdown channel dari /v1/admin/channels, dropdown vendor dari /v1/admin/vendors/health.
import { api } from './api.js';
import { badge, esc, fmt, setMessage } from './ui.js';
import { createPagedTable } from './paged-table.js';
import { renderHeader } from './layout.js';

renderHeader('transaksi');

const $ = id => document.getElementById(id);
const PAGE_SIZE = 25;
const SEARCH_DEBOUNCE_MS = 400;

// ---------- Tab ----------
const tabs = document.querySelectorAll('[role="tab"]');
let outLoaded = false;

function showTab(name) {
  for (const t of tabs) {
    const on = t.dataset.tab === name;
    t.setAttribute('aria-selected', String(on));
  }
  $('panel-in').hidden = name !== 'in';
  $('panel-out').hidden = name !== 'out';
  // Tab Outgoing dimuat saat pertama kali dibuka
  if (name === 'out' && !outLoaded) {
    outLoaded = true;
    out.load();
  }
}

for (const t of tabs) t.onclick = () => showTab(t.dataset.tab);

// ---------- Incoming ----------
const inc = createPagedTable({
  table: $('in-table'),
  pager: $('in-pager'),
  msg: $('msg-in'),
  pageSize: PAGE_SIZE,
  empty: 'Tidak ada transaksi',
  rowId: r => r.id,
  columns: [
    { label: 'Dibayar', html: r => fmt.time(r.paid_at) },
    { label: 'Dibuat', html: r => fmt.time(r.created_at) },
    { label: 'Settled', html: r => fmt.time(r.settled_at) },
    { label: 'Order ID', key: 'order_id' },
    { label: 'ID transaksi', key: 'id', muted: true },
    { label: 'Channel', key: 'channel' },
    { label: 'Vendor', key: 'vendor_code' },
    { label: 'Ref vendor', key: 'vendor_ref_id', muted: true },
    { label: 'Settlement task', key: 'settled_task_id', muted: true },
    { label: 'Status', html: r => badge(r.status) },
    { label: 'Jumlah', num: true, html: r => fmt.rupiah(r.amount) },
    { label: 'Fee', num: true, html: r => fmt.rupiah(r.fee_amount) },
  ],
  fetchPage: async ({ pageSize, cursor }) => {
    const res = await api('/transactions', {
      window: $('in-window').value,
      paid_from: $('in-paid-from').value,
      paid_to: $('in-paid-to').value,
      q: $('in-q').value.trim(),
      channel: $('in-channel').value,
      vendor: $('in-vendor').value,
      status: $('in-status').value,
      limit: pageSize,
      cursor,
    });
    return { items: res.data, next: res.next_cursor };
  },
});

// ---------- Outgoing ----------
const out = createPagedTable({
  table: $('out-table'),
  pager: $('out-pager'),
  msg: $('msg-out'),
  pageSize: PAGE_SIZE,
  empty: 'Tidak ada settlement atau disbursement',
  rowId: r => r.id,
  columns: [
    { label: 'Dibuat', html: r => fmt.time(r.created_at) },
    { label: 'Tipe', key: 'type' },
    // period_date dikirim sebagai timestamp; yang ditampilkan hanya tanggalnya
    { label: 'Periode', html: r => (r.period_date ? esc(r.period_date.slice(0, 10)) : '—') },
    { label: 'Merchant', key: 'merchant_id', muted: true },
    { label: 'Vendor', key: 'vendor_code' },
    { label: 'Bank tujuan', key: 'destination_bank_code' },
    { label: 'Gross', num: true, html: r => fmt.rupiah(r.gross_amount) },
    { label: 'Fee', num: true, html: r => fmt.rupiah(r.fee_amount) },
    { label: 'Net', num: true, html: r => fmt.rupiah(r.net_amount) },
    { label: 'Status', html: r => badge(r.status) },
    { label: 'Percobaan', num: true, html: r => fmt.num(r.attempt) },
    { label: 'Ref vendor', key: 'vendor_ref_id', muted: true },
    { label: 'Error terakhir', key: 'last_error', muted: true },
  ],
  fetchPage: async ({ pageSize, cursor }) => {
    const res = await api('/outbound', {
      window: $('out-window').value,
      created_from: $('out-created-from').value,
      created_to: $('out-created-to').value,
      vendor: $('out-vendor').value,
      status: $('out-status').value,
      limit: pageSize,
      cursor,
    });
    return { items: res.data, next: res.next_cursor };
  },
});

// ---------- Dropdown ----------
function addOptions(select, values) {
  for (const v of values) {
    const o = document.createElement('option');
    o.value = v;
    o.textContent = v;
    select.append(o);
  }
}

async function loadFilterOptions() {
  try {
    const res = await api('/channels');
    addOptions($('in-channel'), res.data.map(c => c.code));
  } catch (err) {
    setMessage($('msg-in'), `Daftar channel gagal dimuat: ${err.message}`);
  }
  try {
    const res = await api('/vendors/health');
    const vendors = [...new Set(res.data.map(v => v.vendor))];
    addOptions($('in-vendor'), vendors);
    addOptions($('out-vendor'), vendors);
  } catch (err) {
    setMessage($('msg-in'), `Daftar vendor gagal dimuat: ${err.message}`);
  }
}

// ---------- Wiring: incoming ----------
for (const id of ['in-window', 'in-paid-from', 'in-paid-to', 'in-channel', 'in-vendor', 'in-status']) {
  $(id).onchange = () => inc.reset();
}
let searchTimer;
$('in-q').oninput = () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => inc.reset(), SEARCH_DEBOUNCE_MS);
};
$('in-reload').onclick = () => inc.reload();

// ---------- Wiring: outgoing ----------
for (const id of ['out-window', 'out-created-from', 'out-created-to', 'out-vendor', 'out-status']) {
  $(id).onchange = () => out.reset();
}
$('out-reload').onclick = () => out.reload();

// ---------- Start ----------
loadFilterOptions();
inc.load();
