// Tabel dan pagination cursor untuk halaman daftar. Dipakai Transaksi dan Log request.
import { esc } from './format.js';

const cellText = (c, r) => {
  if (c.html) return c.html(r);
  const v = r[c.key];
  return v === null || v === undefined || v === '' ? '—' : esc(v);
};

/**
 * Menulis tabel dari definisi kolom: { label, key?, html?(row) → HTML, num?, muted? }.
 * rowId (opsional) menambah data-id dan kelas clickable pada tiap baris.
 */
export function renderTable(el, columns, rows, { empty = 'Tidak ada data', rowId } = {}) {
  const head = columns.map((c) => `<th${c.num ? ' class="num"' : ''}>${esc(c.label)}</th>`).join('');
  const body = rows.length
    ? rows.map((r) => {
        const attr = rowId ? ` class="clickable" data-id="${esc(rowId(r))}"` : '';
        const cells = columns.map((c) => {
          const cls = [c.num && 'num', c.muted && 'muted'].filter(Boolean).join(' ');
          return `<td${cls ? ` class="${cls}"` : ''}>${cellText(c, r)}</td>`;
        }).join('');
        return `<tr${attr}>${cells}</tr>`;
      }).join('')
    : `<tr><td class="empty" colspan="${columns.length}">${esc(empty)}</td></tr>`;
  el.innerHTML = `<table><thead><tr>${head}</tr></thead><tbody>${body}</tbody></table>`;
}

/**
 * Daftar dengan pagination cursor (Sebelumnya / Berikutnya).
 * fetchPage(cursor) → { items, next } dengan next = cursor halaman berikutnya ("" bila habis).
 * cursors[i] adalah cursor untuk halaman i+1, jadi halaman sebelumnya bisa dibuka lagi.
 */
export function createCursorList({ table, pager, msg, columns, empty, rowId, fetchPage, onRowClick }) {
  let page = 1;
  let hasNext = false;
  let seq = 0; // respons permintaan lama diabaikan
  const cursors = [''];

  function drawPager() {
    pager.innerHTML = `
      <span>Halaman ${page}</span>
      <span class="pages">
        <button type="button" data-step="-1"${page > 1 ? '' : ' disabled'}>‹ Sebelumnya</button>
        <button type="button" data-step="1"${hasNext ? '' : ' disabled'}>Berikutnya ›</button>
      </span>`;
  }

  async function load() {
    const id = ++seq;
    msg.textContent = '';
    try {
      const res = await fetchPage(cursors[page - 1] ?? '');
      if (id !== seq) return;
      hasNext = Boolean(res.next);
      cursors[page] = res.next || '';
      renderTable(table, columns, res.items ?? [], { empty, rowId });
      drawPager();
    } catch (err) {
      if (id !== seq) return;
      msg.textContent = err.message || 'Gagal memuat data';
    }
  }

  pager.onclick = (e) => {
    const btn = e.target.closest('button[data-step]');
    if (!btn || btn.disabled) return;
    page += Number(btn.dataset.step);
    load();
  };

  if (onRowClick) {
    table.onclick = (e) => {
      const tr = e.target.closest('tr[data-id]');
      if (tr) onRowClick(tr.dataset.id);
    };
  }

  return {
    load,
    reload: load,
    reset() {
      page = 1;
      cursors.length = 1;
      return load();
    },
  };
}
