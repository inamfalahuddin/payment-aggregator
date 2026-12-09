// logs.js — log request (http_exchanges). Sumber: GET /v1/admin/logs.
import { api } from './api.js';
import { esc, fmt, badge } from './ui.js';
import { createPagedTable } from './paged-table.js';
import { renderHeader } from './layout.js';

renderHeader('logs');

const $ = id => document.getElementById(id);

const logs = createPagedTable({
  table: $('logs'),
  pager: $('log-pager'),
  msg: $('msg-log'),
  pageSize: 25,
  empty: 'Belum ada log',
  rowId: r => r.id,
  columns: [
    { label: 'Waktu', html: r => fmt.time(r.created_at) },
    { label: 'Request', html: r => `<code>${esc(r.method)}</code> ${esc(r.path)}` },
    { label: 'HTTP', html: r => badge(r.status_code) },
    { label: 'Latensi', num: true, html: r => fmt.ms(r.latency_ms) },
    { label: 'IP', key: 'remote_ip', muted: true },
    { label: 'Request ID', key: 'request_id', muted: true },
  ],
  fetchPage: async ({ pageSize, cursor }) => {
    const res = await api('/logs', {
      window: $('f-window').value,
      min_status: $('f-min-status').value,
      limit: pageSize,
      before: cursor,
    });
    return { items: res.data, next: res.next_before ? String(res.next_before) : '' };
  },
});

$('f-window').onchange = () => logs.reset();
$('f-min-status').onchange = () => logs.reset();
$('reload').onclick = () => logs.reload();

logs.load();
