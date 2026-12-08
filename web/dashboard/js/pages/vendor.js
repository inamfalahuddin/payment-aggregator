import { renderChart } from '../chart.js';
import { seriesFrom, esc } from '../format.js';
import { vendorHealth, setCircuit } from '../api.js';

let timer = null;
let loadedRows = [];
let listEl = null;
let msgEl = null;
let root = null;

const CIRCUIT = {
  OPEN: ['critical', '✖ Terbuka'],
  HALF_OPEN: ['warning', '▲ Setengah'],
  CLOSED: ['good', '● Tertutup'],
};

export function render(r) {
  root = r;
  root.innerHTML = `
    <section class="card">
      <header><h2>Status vendor</h2><button class="secondary" type="button" id="reload">Muat ulang</button></header>
      <p class="error" id="msg"></p>
      <div id="vendor-table"></div>
      <p class="note">"Paksa buka" menghentikan panggilan ke vendor sampai di-reset; channel akan langsung memakai vendor berikutnya.</p>
    </section>
    <section class="grid2">
      <div class="chart" id="c-calls"></div>
      <div class="chart" id="c-errs"></div>
    </section>`;
  listEl = root.querySelector('#vendor-table');
  msgEl = root.querySelector('#msg');
  root.querySelector('#reload').addEventListener('click', load);
  listEl.addEventListener('click', onAction);
  load();
  timer = setInterval(load, 10000);
}

export function destroy() {
  clearInterval(timer);
  timer = null;
  root = null;
}

async function load() {
  try {
    loadedRows = await vendorHealth();
    msgEl.textContent = '';
    drawTable();
  } catch (err) {
    msgEl.textContent = `${err.message} — periksa IP dan peran admin di kanan atas.`;
  }
}

function drawTable() {
  listEl.innerHTML = `<table>
    <thead><tr><th>Vendor</th><th>Circuit</th><th>Routing</th><th>Gagal berurutan</th><th>Error terakhir</th><th>Aksi</th></tr></thead>
    <tbody>${loadedRows.map((r) => {
      const [cls, label] = CIRCUIT[r.circuit] ?? ['muted', esc(r.circuit)];
      return `<tr>
        <td><strong>${esc(r.vendor)}</strong></td>
        <td><span class="badge ${cls}">${label}</span></td>
        <td><span class="badge ${r.healthy ? 'good' : 'critical'}">${r.healthy ? '● Dipakai' : '✖ Dilewati'}</span></td>
        <td>${esc(r.consecutive_failures)}</td>
        <td class="err-cell">${esc(r.last_error || '—')}</td>
        <td class="actions">
          <button class="danger" data-action="FORCE_OPEN" data-vendor="${esc(r.vendor)}" ${r.circuit === 'OPEN' ? 'disabled' : ''}>Paksa buka</button>
          <button class="secondary" data-action="RESET" data-vendor="${esc(r.vendor)}">Reset</button>
        </td></tr>`;
    }).join('') || '<tr><td colspan="6" class="muted">Belum ada data vendor</td></tr>'}</tbody></table>`;
}

async function onAction(e) {
  const btn = e.target.closest('button[data-action]');
  if (!btn) return;
  btn.disabled = true;
  try {
    await setCircuit(btn.dataset.vendor, btn.dataset.action);
    await load();
  } catch (err) {
    msgEl.textContent = err.message;
    btn.disabled = false;
  }
}

export function update(r, state) {
  renderChart(r.querySelector('#c-calls'), {
    id: 'vd-calls', title: 'Panggilan vendor per detik',
    series: seriesFrom(state.points, (p) => p.vendorCallsPs),
    format: (v) => v.toFixed(2),
  });
  renderChart(r.querySelector('#c-errs'), {
    id: 'vd-errs', title: 'Gagal vendor (%)',
    series: seriesFrom(state.points, (p) => p.vendorErrPct),
    format: (v) => `${v.toFixed(0)}%`,
  });
}
