// Log request (halaman terpisah): daftar http_exchanges, klik baris untuk header dan body.
// Sumber: GET /v1/admin/logs dan GET /v1/admin/logs/:id.
import { esc, clock } from '../format.js';
import { adminGet } from '../api.js';
import { createCursorList } from '../table.js';

const PAGE = 25;
const statusClass = (code) => (code >= 500 ? 'critical' : code >= 400 ? 'warning' : 'good');

let root = null;
let list = null;

export function render(r) {
  root = r;
  root.innerHTML = `
    <section class="toolbar">
      <label>Rentang <select id="l-window">
        <option value="1h">1 jam</option><option value="24h" selected>24 jam</option>
        <option value="7d">7 hari</option><option value="30d">30 hari</option></select></label>
      <label>HTTP minimal <select id="l-min">
        <option value="">Semua</option><option value="400">400+</option><option value="500">500+</option></select></label>
      <button class="secondary" type="button" id="l-reload">Muat ulang</button>
    </section>
    <section class="card">
      <header><h2>Log request</h2></header>
      <p class="msg error" id="l-msg"></p>
      <div id="l-table"></div>
      <nav class="pagination" id="l-pager"></nav>
      <div id="l-detail" class="detail"></div>
    </section>`;

  const $ = (id) => root.querySelector(`#${id}`);

  list = createCursorList({
    table: $('l-table'),
    pager: $('l-pager'),
    msg: $('l-msg'),
    empty: 'Belum ada log',
    rowId: (r) => r.id,
    onRowClick: showDetail,
    columns: [
      { label: 'Waktu', html: (r) => (r.created_at ? esc(new Date(r.created_at).toLocaleString('id-ID', { hour12: false })) : '—') },
      { label: 'Request', html: (r) => `<code>${esc(r.method)}</code> ${esc(r.path)}` },
      { label: 'HTTP', html: (r) => `<span class="badge ${statusClass(r.status_code)}">${esc(r.status_code)}</span>` },
      { label: 'Latensi', num: true, html: (r) => (r.latency_ms == null ? '—' : `${r.latency_ms.toFixed(1)} ms`) },
      { label: 'IP', key: 'remote_ip', muted: true },
      { label: 'Request ID', key: 'request_id', muted: true },
    ],
    fetchPage: async (cursor) => {
      const res = await adminGet('/logs', {
        window: $('l-window').value,
        min_status: $('l-min').value,
        limit: PAGE,
        before: cursor,
      });
      return { items: res.data, next: res.next_before ? String(res.next_before) : '' };
    },
  });

  $('l-window').addEventListener('change', () => list.reset());
  $('l-min').addEventListener('change', () => list.reset());
  $('l-reload').addEventListener('click', () => list.reload());
  list.load();
}

async function showDetail(id) {
  const box = root.querySelector('#l-detail');
  box.textContent = 'Memuat detail…';
  try {
    const d = await adminGet(`/logs/${encodeURIComponent(id)}`);
    box.innerHTML = `
      <h3>${esc(d.method)} ${esc(d.path)} · ${esc(d.status_code)} · ${esc(clock(new Date(d.created_at).getTime() / 1000))}</h3>
      <p class="muted small">Request ID ${esc(d.request_id)}</p>
      <h3>Header request</h3><pre>${esc(JSON.stringify(d.request_headers ?? [], null, 2))}</pre>
      <h3>Body request${d.request_body_truncated ? ' (terpotong)' : ''}</h3><pre>${esc(d.request_body || '—')}</pre>
      <h3>Header response</h3><pre>${esc(JSON.stringify(d.response_headers ?? [], null, 2))}</pre>
      <h3>Body response${d.response_body_truncated ? ' (terpotong)' : ''}</h3><pre>${esc(d.response_body || '—')}</pre>`;
  } catch (err) {
    box.textContent = `Detail gagal dimuat: ${err.message}`;
  }
}

export function destroy() {
  root = null;
  list = null;
}
