// ui.js — format, esc, tone/badge, KPI, tabel, pesan, tema.
// Ubah locale atau mata uang hanya di bagian ini.
const LOCALE = 'id-ID';
const CURRENCY = 'IDR';

const nf  = new Intl.NumberFormat(LOCALE);
const rf  = new Intl.NumberFormat(LOCALE, { style: 'currency', currency: CURRENCY, maximumFractionDigits: 0 });
const df  = new Intl.NumberFormat(LOCALE, { maximumFractionDigits: 1 });
const tf  = new Intl.DateTimeFormat(LOCALE, { day: '2-digit', month: '2-digit', year: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' });

// Nilai kosong ditampilkan sebagai '—'
const orDash = f => v => (v === null || v === undefined || v === '' ? '—' : f(v));

export const fmt = {
  num:    orDash(n => nf.format(n)),
  rupiah: orDash(n => rf.format(n)),
  pct:    orDash(n => `${df.format(n)}%`),
  ms:     orDash(n => `${df.format(n)} ms`),
  bytes:  orDash(n => {
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let v = n, i = 0;
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
    return `${df.format(v)} ${units[i]}`;
  }),
  time:   orDash(d => {
    const t = new Date(d);
    return Number.isNaN(t.getTime()) ? '—' : tf.format(t);
  }),
};

// Escape HTML untuk teks dari API
const ESC = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
export const esc = v => String(v ?? '').replace(/[&<>"']/g, c => ESC[c]);

// Peta status → tone. Untuk status baru, cukup tambah satu baris di sini.
const TONE = {
  SUCCESS: 'good',
  PENDING: 'warn',
  PENDING_AMBIGUOUS: 'warn',
  FAILED: 'critical',
  EXPIRED: 'critical',
  ERROR: 'critical',
  CANCELLED: '',
  REFUNDED: '',
};

// Kode HTTP (3 digit) dipetakan dari kelasnya; sisanya dicari di TONE.
export function toneOf(v) {
  if (/^\d{3}$/.test(String(v))) {
    const code = Number(v);
    if (code >= 500) return 'critical';
    if (code >= 400) return 'warn';
    return code >= 200 && code < 400 ? 'good' : '';
  }
  return TONE[String(v).toUpperCase()] ?? '';
}

export function badge(v, label = v) {
  const tone = toneOf(v);
  return `<span class="badge${tone ? ` ${tone}` : ''}">${esc(label)}</span>`;
}

// KPI: { label, value, sub?, badge?: { tone, text } }
export function renderKpis(el, items) {
  el.innerHTML = items.map(k => {
    const b = k.badge ? `<span class="badge ${esc(k.badge.tone)}">${esc(k.badge.text)}</span>` : '';
    const s = k.sub ? `<span class="sub">${esc(k.sub)}</span>` : '';
    const meta = b || s ? `<span class="meta">${b}${s}</span>` : '';
    return `<article class="kpi">
  <span class="label">${esc(k.label)}</span>
  <span class="value">${esc(k.value)}</span>
  ${meta}
</article>`;
  }).join('');
}

const cellHtml = (c, r) => {
  if (c.html) return c.html(r);
  const v = r[c.key];
  return v === null || v === undefined || v === '' ? '—' : esc(v);
};

// Tabel dari definisi kolom: { label, key?, html?, num?, muted? }
export function renderTable(el, columns, rows, { empty = 'Tidak ada data', rowId } = {}) {
  const head = columns
    .map(c => `<th${c.num ? ' class="num"' : ''}>${esc(c.label)}</th>`)
    .join('');

  const body = rows.length
    ? rows.map(r => {
        const attr = rowId ? ` class="clickable" data-id="${esc(rowId(r))}"` : '';
        const cells = columns.map(c => {
          const cls = [c.num && 'num', c.muted && 'muted'].filter(Boolean).join(' ');
          return `<td${cls ? ` class="${cls}"` : ''}>${cellHtml(c, r)}</td>`;
        }).join('');
        return `<tr${attr}>${cells}</tr>`;
      }).join('')
    : `<tr><td class="empty" colspan="${columns.length}">${esc(empty)}</td></tr>`;

  el.innerHTML = `<table><thead><tr>${head}</tr></thead><tbody>${body}</tbody></table>`;
}

// Isi pesan; tanpa teks = kosongkan (elemen tersembunyi lewat :empty)
export function setMessage(el, text = '') {
  el.textContent = text;
}

// Tema: 'system' | 'light' | 'dark', disimpan di localStorage
export function initTheme(select, key = 'theme') {
  const root = document.documentElement;
  const apply = v => { root.dataset.theme = v; };

  let saved = 'system';
  try { saved = localStorage.getItem(key) || 'system'; } catch { /* storage diblokir */ }
  select.value = saved;
  apply(saved);

  select.addEventListener('change', () => {
    try { localStorage.setItem(key, select.value); } catch { /* storage diblokir */ }
    apply(select.value);
  });
}
