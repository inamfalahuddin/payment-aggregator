// pagination.js — komponen pagination (mode offset dan cursor).
import { esc, fmt } from './ui.js';

// Susun nomor halaman: 1 … 5 [6] 7 … 14
function pageItems(cur, last) {
  const pages = [...new Set([1, last, cur - 1, cur, cur + 1])]
    .filter(p => p >= 1 && p <= last)
    .sort((a, b) => a - b);

  const out = [];
  let prev = 0;
  for (const p of pages) {
    if (p - prev === 2) out.push(prev + 1); // celah satu halaman: tampilkan saja
    else if (p - prev > 2) out.push('…');
    out.push(p);
    prev = p;
  }
  return out;
}

// total: angka → mode offset; null → mode cursor (pakai hasNext)
export function renderPagination(el, {
  page, pageSize, total = null, hasNext = false,
  pageSizes = [10, 25, 50, 100], onChange,
}) {
  const offset = total !== null;
  const last = offset ? Math.max(1, Math.ceil(total / pageSize)) : 0;
  const canPrev = page > 1;
  const canNext = offset ? page < last : hasNext;

  let info;
  if (!offset) info = `Halaman ${page}`;
  else if (total === 0) info = 'Tidak ada data';
  else info = `Menampilkan ${fmt.num((page - 1) * pageSize + 1)}–${fmt.num(Math.min(page * pageSize, total))} dari ${fmt.num(total)}`;

  const numbers = offset
    ? pageItems(page, last).map(p => p === '…'
        ? '<span class="gap">…</span>'
        : `<button type="button" data-page="${p}"${p === page ? ' class="primary" aria-current="page"' : ''}>${p}</button>`
      ).join('')
    : '';

  el.innerHTML = `
  <span>${esc(info)}</span>
  <span class="pages">
    <button type="button" data-page="${page - 1}" aria-label="Halaman sebelumnya"${canPrev ? '' : ' disabled'}>‹</button>
    ${numbers}
    <button type="button" data-page="${page + 1}" aria-label="Halaman berikutnya"${canNext ? '' : ' disabled'}>›</button>
  </span>
  <label>Per halaman
    <select>${pageSizes.map(s => `<option value="${s}"${s === pageSize ? ' selected' : ''}>${s}</option>`).join('')}</select>
  </label>`;

  // Handler dipasang ulang tiap render, jadi tidak menumpuk
  el.onclick = e => {
    const btn = e.target.closest('button[data-page]');
    if (btn && !btn.disabled) onChange({ page: Number(btn.dataset.page), pageSize });
  };
  el.onchange = e => {
    if (e.target.tagName === 'SELECT') onChange({ page: 1, pageSize: Number(e.target.value) });
  };
}
