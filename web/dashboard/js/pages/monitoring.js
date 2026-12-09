// Monitoring: ikhtisar transaksi (KPI dan ringkasan per channel dari transaction.inbound)
// dan broker NATS, dalam satu halaman. Sumber: GET /v1/admin/transactions/summary dan /metrics.
import * as broker from './broker.js';
import { kpi } from '../ui.js';
import { adminGet } from '../api.js';
import { renderTable } from '../table.js';

const SUMMARY_MS = 30000;
const nf = new Intl.NumberFormat('id-ID');
const rf = new Intl.NumberFormat('id-ID', { style: 'currency', currency: 'IDR', maximumFractionDigits: 0 });
const n = (v) => (v == null ? '—' : nf.format(v));
const rp = (v) => (v == null ? '—' : rf.format(v));
const pct = (v) => `${(v ?? 0).toFixed(1)}%`;
// Success rate: ≥95 normal, ≥80 perlu perhatian, selain itu kritis
const rateStatus = (p) => (p >= 95 ? 'good' : p >= 80 ? 'warning' : 'critical');

let root = null;
let brokerEl = null;
let timer = null;

export function render(r) {
  root = r;
  root.innerHTML = `
    <section class="toolbar">
      <label>Rentang <select id="m-window">
        <option value="1h">1 jam</option><option value="24h" selected>24 jam</option>
        <option value="7d">7 hari</option><option value="30d">30 hari</option></select></label>
      <button class="secondary" type="button" id="m-reload">Muat ulang</button>
    </section>
    <section class="kpis" id="m-kpis"></section>
    <section class="card">
      <header><h2>Ringkasan per channel</h2></header>
      <p class="msg error" id="m-msg"></p>
      <div id="m-channels"></div>
    </section>
    <section class="card">
      <header><h2>Broker NATS</h2><span class="muted small">diperbarui tiap 5 detik</span></header>
      <div id="m-broker"></div>
    </section>`;

  brokerEl = root.querySelector('#m-broker');
  broker.render(brokerEl);

  root.querySelector('#m-window').addEventListener('change', loadSummary);
  root.querySelector('#m-reload').addEventListener('click', loadSummary);
  loadSummary();
  timer = setInterval(loadSummary, SUMMARY_MS);
}

async function loadSummary() {
  if (!root) return;
  const win = root.querySelector('#m-window');
  const msg = root.querySelector('#m-msg');
  try {
    const s = await adminGet('/transactions/summary', { window: win.value });
    const t = s.totals;
    const windowText = win.selectedOptions[0].textContent;

    root.querySelector('#m-kpis').innerHTML = [
      kpi({ label: 'Total transaksi', value: n(t.total), sub: `rentang ${windowText}` }),
      kpi({ label: 'Sukses', value: n(t.success), status: rateStatus(t.success_rate_pct), sub: `success rate ${pct(t.success_rate_pct)}` }),
      kpi({ label: 'Pending', value: n(t.pending), status: t.pending > 0 ? 'warning' : 'good', sub: 'menunggu pembayaran' }),
      kpi({ label: 'Gagal', value: n(t.failed), status: t.failed > 0 ? 'critical' : 'good', sub: 'gagal, kedaluwarsa, batal' }),
      kpi({ label: 'GMV sukses', value: rp(t.gmv_success), sub: `fee ${rp(t.fee_success)}` }),
      kpi({ label: 'Refund', value: rp(t.refunded_amount), sub: 'jumlah dikembalikan' }),
    ].join('');

    renderTable(root.querySelector('#m-channels'), [
      { label: 'Channel', key: 'channel' },
      { label: 'Total', num: true, html: (r) => n(r.total) },
      { label: 'Sukses', num: true, html: (r) => n(r.success) },
      { label: 'Pending', num: true, html: (r) => n(r.pending) },
      { label: 'Gagal', num: true, html: (r) => n(r.failed) },
      { label: 'Success rate', num: true, html: (r) => `<span class="badge ${rateStatus(r.success_rate_pct)}">${pct(r.success_rate_pct)}</span>` },
      { label: 'GMV sukses', num: true, html: (r) => rp(r.gmv_success) },
      { label: 'Fee sukses', num: true, html: (r) => rp(r.fee_success) },
    ], s.channels ?? [], { empty: 'Tidak ada transaksi di rentang ini' });

    msg.textContent = '';
  } catch (err) {
    msg.textContent = `Ringkasan gagal dimuat: ${err.message}`;
  }
}

// Panel broker memakai state dari monitor (poll /metrics) yang sama dengan halaman lain.
export function update(_root, state) {
  if (brokerEl) broker.update(brokerEl, state);
}

export function destroy() {
  clearInterval(timer);
  timer = null;
  root = null;
  brokerEl = null;
}
