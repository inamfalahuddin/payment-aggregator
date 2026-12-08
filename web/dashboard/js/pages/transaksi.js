// Transactions and logs: summary per channel, transaction list, and request log.
import { esc, clock } from '../format.js';
import { kpi } from '../ui.js';
import { getJSON } from '../api.js';

const idr = new Intl.NumberFormat('id-ID', { style: 'currency', currency: 'IDR', maximumFractionDigits: 0 });
const money = (v) => (v == null ? '—' : idr.format(v));
const stamp = (iso) => (iso ? new Date(iso).toLocaleString('id-ID', { hour12: false }) : '—');
const pctText = (v) => `${(v ?? 0).toFixed(1)}%`;
const PAGE = 25;
const STATUS_CLASS = {
  SUCCESS: 'good',
  PENDING: 'warning',
  PENDING_AMBIGUOUS: 'warning',
  FAILED: 'critical',
  EXPIRED: 'critical',
  CANCELLED: 'muted',
  REFUNDED: 'muted',
  PARTIALLY_REFUNDED: 'muted',
};

let timer = null;
let root = null;
let st = null;

function freshState() {
  return {
    window: '24h',
    channel: '',
    status: '',
    minStatus: '',
    channels: [],
    txItems: [],
    txNext: '',
    logItems: [],
    logNext: 0,
  };
}

export function render(r) {
  root = r;
  st = freshState();
  root.innerHTML = `
    <section class="toolbar">
      <label>Rentang <select id="f-window">
        <option value="1h">1 jam</option><option value="24h" selected>24 jam</option>
        <option value="7d">7 hari</option><option value="30d">30 hari</option></select></label>
      <label>Channel <select id="f-channel"><option value="">Semua channel</option></select></label>
      <label>Status <select id="f-status">
        <option value="">Semua status</option><option>SUCCESS</option><option>PENDING</option>
        <option>PENDING_AMBIGUOUS</option><option>FAILED</option><option>EXPIRED</option>
        <option>CANCELLED</option><option>REFUNDED</option><option>PARTIALLY_REFUNDED</option></select></label>
      <button class="secondary" type="button" id="reload">Muat ulang</button>
    </section>
    <section class="kpis" id="kpis"></section>
    <section class="card">
      <header><h2>Ringkasan per channel</h2></header>
      <p class="msg error" id="msg-summary"></p>
      <div id="channels"></div>
    </section>
    <section class="card">
      <header><h2>Daftar transaksi</h2></header>
      <p class="msg error" id="msg-tx"></p>
      <div id="txs"></div>
      <div class="more"><button class="secondary" type="button" id="tx-more" hidden>Muat lagi</button></div>
    </section>
    <section class="card">
      <header><h2>Log request</h2>
        <label>Tampilkan <select id="f-min">
          <option value="">Semua</option><option value="400">Error (≥400)</option><option value="500">Server error (≥500)</option></select></label>
      </header>
      <p class="msg error" id="msg-log"></p>
      <div id="logs"></div>
      <div class="more"><button class="secondary" type="button" id="log-more" hidden>Muat lagi</button></div>
      <div id="log-detail"></div>
    </section>`;

  const $ = (sel) => root.querySelector(sel);
  $('#f-window').addEventListener('change', (e) => { st.window = e.target.value; reloadAll(); });
  $('#f-channel').addEventListener('change', (e) => { st.channel = e.target.value; reloadTx(); });
  $('#f-status').addEventListener('change', (e) => { st.status = e.target.value; reloadTx(); });
  $('#f-min').addEventListener('change', (e) => { st.minStatus = e.target.value; reloadLogs(); });
  $('#reload').addEventListener('click', reloadAll);
  $('#tx-more').addEventListener('click', loadMoreTx);
  $('#log-more').addEventListener('click', loadMoreLogs);
  $('#channels').addEventListener('click', (e) => {
    const tr = e.target.closest('tr[data-channel]');
    if (!tr) return;
    st.channel = tr.dataset.channel;
    $('#f-channel').value = st.channel;
    reloadTx();
  });
  $('#logs').addEventListener('click', (e) => {
    const tr = e.target.closest('tr[data-id]');
    if (tr) showLog(tr.dataset.id);
  });

  reloadAll();
  timer = setInterval(loadSummary, 10000);
}

export function destroy() {
  clearInterval(timer);
  timer = null;
  root = null;
}

// The metrics poll does not drive this page; it has its own refresh timer.
export function update() {}

function msg(id, text) {
  const el = root?.querySelector(id);
  if (el) el.textContent = text;
}

function reloadAll() {
  loadSummary();
  reloadTx();
  reloadLogs();
}

async function loadSummary() {
  try {
    const s = await getJSON(`/v1/admin/transactions/summary?window=${st.window}`);
    msg('#msg-summary', '');
    drawSummary(s);
  } catch (err) {
    msg('#msg-summary', err.message);
  }
}

function drawSummary(s) {
  const t = s.totals;
  root.querySelector('#kpis').innerHTML = [
    kpi({ label: 'Total transaksi', value: String(t.total), sub: `rentang ${s.window}` }),
    kpi({
      label: 'Sukses',
      value: String(t.success),
      status: t.total === 0 ? 'neutral' : t.success_rate_pct >= 95 ? 'good' : t.success_rate_pct >= 80 ? 'warning' : 'critical',
      sub: `${pctText(t.success_rate_pct)} dari total`,
    }),
    kpi({ label: 'GMV sukses', value: money(t.gmv_success), sub: 'jumlah pembayaran sukses' }),
    kpi({ label: 'Fee sukses', value: money(t.fee_success), sub: 'pendapatan fee' }),
    kpi({ label: 'Pending', value: String(t.pending), status: t.pending > 0 ? 'warning' : 'good', sub: 'menunggu pembayaran' }),
    kpi({ label: 'Gagal', value: String(t.failed), status: t.failed > 0 ? 'critical' : 'good', sub: 'gagal, kedaluwarsa, batal' }),
  ].join('');

  // Keep the channel filter in sync with what exists in this window.
  const names = s.channels.map((c) => c.channel);
  const sel = root.querySelector('#f-channel');
  if (names.join('|') !== st.channels.join('|')) {
    st.channels = names;
    sel.innerHTML = '<option value="">Semua channel</option>' + names.map((n) => `<option value="${esc(n)}">${esc(n)}</option>`).join('');
    sel.value = names.includes(st.channel) ? st.channel : '';
    if (!names.includes(st.channel)) st.channel = '';
  }

  const rows = s.channels.map((c) => `<tr class="clickable ${c.channel === st.channel ? 'selected' : ''}" data-channel="${esc(c.channel)}">
      <td><strong>${esc(c.channel)}</strong></td><td>${c.total}</td><td>${c.success}</td><td>${c.pending}</td><td>${c.failed}</td>
      <td>${pctText(c.success_rate_pct)}</td><td>${money(c.gmv_success)}</td><td>${money(c.fee_success)}</td><td>${money(c.refunded_amount)}</td></tr>`).join('');
  root.querySelector('#channels').innerHTML = `<table>
    <thead><tr><th>Channel</th><th>Total</th><th>Sukses</th><th>Pending</th><th>Gagal</th><th>Rate</th><th>GMV sukses</th><th>Fee</th><th>Refund</th></tr></thead>
    <tbody>${rows || '<tr><td colspan="9" class="muted">Belum ada transaksi di rentang ini</td></tr>'}</tbody>
    ${s.channels.length ? `<tfoot><tr><th>Total</th><th>${t.total}</th><th>${t.success}</th><th>${t.pending}</th><th>${t.failed}</th>
      <th>${pctText(t.success_rate_pct)}</th><th>${money(t.gmv_success)}</th><th>${money(t.fee_success)}</th><th>${money(t.refunded_amount)}</th></tr></tfoot>` : ''}
  </table>`;
}

function txQuery(cursor) {
  const q = new URLSearchParams({ window: st.window, limit: String(PAGE) });
  if (st.channel) q.set('channel', st.channel);
  if (st.status) q.set('status', st.status);
  if (cursor) q.set('cursor', cursor);
  return q.toString();
}

async function reloadTx() {
  try {
    const res = await getJSON(`/v1/admin/transactions?${txQuery('')}`);
    st.txItems = res.data;
    st.txNext = res.next_cursor;
    msg('#msg-tx', '');
    drawTx();
  } catch (err) {
    msg('#msg-tx', err.message);
  }
}

async function loadMoreTx() {
  if (!st.txNext) return;
  try {
    const res = await getJSON(`/v1/admin/transactions?${txQuery(st.txNext)}`);
    st.txItems = [...st.txItems, ...res.data];
    st.txNext = res.next_cursor;
    drawTx();
  } catch (err) {
    msg('#msg-tx', err.message);
  }
}

function drawTx() {
  const rows = st.txItems.map((t) => `<tr>
      <td>${esc(stamp(t.created_at))}</td>
      <td><code>${esc(t.order_id)}</code><div class="muted small">${esc(t.merchant_id)}</div></td>
      <td>${esc(t.channel)}</td><td>${esc(t.vendor_code)}</td>
      <td class="num">${money(t.amount)}</td><td class="num">${money(t.fee_amount)}</td>
      <td><span class="badge ${STATUS_CLASS[t.status] ?? 'muted'}">${esc(t.status)}</span></td>
      <td class="muted small">${esc(t.vendor_ref_id || '—')}</td></tr>`).join('');
  root.querySelector('#txs').innerHTML = `<table>
    <thead><tr><th>Waktu</th><th>Order</th><th>Channel</th><th>Vendor</th><th>Jumlah</th><th>Fee</th><th>Status</th><th>Ref vendor</th></tr></thead>
    <tbody>${rows || '<tr><td colspan="8" class="muted">Tidak ada transaksi sesuai filter</td></tr>'}</tbody></table>`;
  root.querySelector('#tx-more').hidden = !st.txNext;
}

async function reloadLogs() {
  try {
    const res = await getJSON(`/v1/admin/logs?${logQuery(0)}`);
    st.logItems = res.data;
    st.logNext = res.next_before;
    msg('#msg-log', '');
    drawLogs();
  } catch (err) {
    msg('#msg-log', err.message);
  }
}

function logQuery(before) {
  const q = new URLSearchParams({ window: st.window, limit: String(PAGE) });
  if (st.minStatus) q.set('min_status', st.minStatus);
  if (before) q.set('before', String(before));
  return q.toString();
}

async function loadMoreLogs() {
  if (!st.logNext) return;
  try {
    const res = await getJSON(`/v1/admin/logs?${logQuery(st.logNext)}`);
    st.logItems = [...st.logItems, ...res.data];
    st.logNext = res.next_before;
    drawLogs();
  } catch (err) {
    msg('#msg-log', err.message);
  }
}

function statusClass(code) {
  return code >= 500 ? 'critical' : code >= 400 ? 'warning' : 'good';
}

function drawLogs() {
  const rows = st.logItems.map((l) => `<tr class="clickable" data-id="${l.id}">
      <td>${esc(stamp(l.created_at))}</td>
      <td><code>${esc(l.method)}</code> ${esc(l.path)}</td>
      <td><span class="badge ${statusClass(l.status_code)}">${l.status_code}</span></td>
      <td class="num">${(l.latency_ms ?? 0).toFixed(1)} ms</td>
      <td class="muted small">${esc(l.merchant_id || '—')}</td>
      <td class="muted small">${esc(l.request_id)}</td></tr>`).join('');
  root.querySelector('#logs').innerHTML = `<table>
    <thead><tr><th>Waktu</th><th>Request</th><th>Status</th><th>Latensi</th><th>Merchant</th><th>Request ID</th></tr></thead>
    <tbody>${rows || '<tr><td colspan="6" class="muted">Belum ada log di rentang ini</td></tr>'}</tbody></table>`;
  root.querySelector('#log-more').hidden = !st.logNext;
}

function pretty(body) {
  if (!body) return '<span class="muted">(kosong)</span>';
  try {
    return esc(JSON.stringify(JSON.parse(body), null, 2));
  } catch {
    return esc(body);
  }
}

async function showLog(id) {
  const box = root.querySelector('#log-detail');
  try {
    const d = await getJSON(`/v1/admin/logs/${encodeURIComponent(id)}`);
    const headers = (hs) => (hs?.length ? hs.map((h) => `${esc(h.name)}: ${esc(h.value)}`).join('\n') : '(tidak ada)');
    box.innerHTML = `<div class="detail">
      <h3>Log #${d.id} — ${esc(d.method)} ${esc(d.path)} → ${d.status_code}</h3>
      <p class="muted small">${esc(stamp(d.created_at))} · IP ${esc(d.remote_ip)} · ${d.latency_ms.toFixed(1)} ms · request ${esc(d.request_id)}</p>
      <div class="cols">
        <div><h4>Request header</h4><pre>${headers(d.request_headers)}</pre>
          <h4>Request body${d.request_body_truncated ? ' (terpotong)' : ''}</h4><pre>${pretty(d.request_body)}</pre></div>
        <div><h4>Response header</h4><pre>${headers(d.response_headers)}</pre>
          <h4>Response body${d.response_body_truncated ? ' (terpotong)' : ''}</h4><pre>${pretty(d.response_body)}</pre></div>
      </div></div>`;
  } catch (err) {
    box.innerHTML = `<p class="error">${esc(err.message)}</p>`;
  }
}
