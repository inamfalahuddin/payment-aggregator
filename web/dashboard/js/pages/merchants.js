// Merchant: saldo floating (saldo aktif) dan payable (saldo yang siap di-settle) per merchant.
// Sumber: GET /v1/admin/merchants. Total dihitung server dari seluruh merchant, bukan hanya baris yang tampil.
import { esc, money, when } from '../format.js';
import { adminGet } from '../api.js';
import { createCursorList } from '../table.js';
import { kpi } from '../ui.js';

let root = null;
let list = null;

export function render(r) {
  root = r;
  root.innerHTML = `
    <section class="kpis" id="m-totals"></section>
    <section class="toolbar">
      <button class="secondary" type="button" id="m-reload">Muat ulang</button>
    </section>
    <section class="card">
      <header><h2>Merchant</h2></header>
      <p class="msg error" id="m-msg"></p>
      <div id="m-table"></div>
      <nav class="pagination" id="m-pager"></nav>
    </section>`;

  const $ = (id) => root.querySelector(`#${id}`);

  list = createCursorList({
    table: $('m-table'),
    pager: $('m-pager'),
    msg: $('m-msg'),
    empty: 'Belum ada merchant',
    rowId: (r) => r.id,
    columns: [
      { label: 'Merchant', html: (r) => `<strong>${esc(r.name)}</strong><br><code class="muted">${esc(r.id)}</code>` },
      { label: 'Status', html: (r) => `<span class="badge ${r.status === 'ACTIVE' ? 'good' : 'muted'}">${esc(r.status)}</span>` },
      { label: 'Floating (saldo aktif)', num: true, html: (r) => money(r.active_balance) },
      { label: 'Payable (siap settle)', num: true, html: (r) => `<strong>${money(r.settle_balance)}</strong>` },
      { label: 'Diperbarui', muted: true, html: (r) => when(r.updated_at) },
    ],
    fetchPage: async () => {
      const res = await adminGet('/merchants');
      renderTotals(res.totals);
      return { items: res.data, next: '' };
    },
  });

  $('m-reload').addEventListener('click', () => list.reload());
  list.load();
}

function renderTotals(t) {
  const box = root?.querySelector('#m-totals');
  if (!box || !t) return;
  box.innerHTML = [
    kpi({ label: 'Total floating', value: money(t.active_balance), sub: 'saldo aktif semua merchant' }),
    kpi({ label: 'Total payable', value: money(t.settle_balance), sub: 'siap di-settle' }),
  ].join('');
}

export function destroy() {
  root = null;
  list = null;
}
