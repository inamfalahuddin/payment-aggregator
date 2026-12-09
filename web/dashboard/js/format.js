// Formatting helpers and series builders shared by the pages.

export const num = (v, digits = 2) => (v == null || Number.isNaN(v) ? '—' : v.toFixed(digits));
export const pct = (v) => (v == null ? '—' : `${v.toFixed(2)}%`);
export const ms = (v) => (v == null || Number.isNaN(v) ? '—' : `${v.toFixed(0)} ms`);

export function bytes(v) {
  if (v == null) return '—';
  const units = ['B', 'KB', 'MB', 'GB'];
  let i = 0;
  let n = v;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

export const clock = (sec) => new Date(sec * 1000).toLocaleTimeString('id-ID', { hour12: false });

// Rupiah tanpa desimal. null tampil sebagai —.
export const money = (v) => (v == null ? '—' : new Intl.NumberFormat('id-ID', { style: 'currency', currency: 'IDR', maximumFractionDigits: 0 }).format(v));

// Tanggal dan jam lokal (WIB). Nilai kosong atau tidak valid tampil sebagai —.
export const when = (v) => {
  if (!v) return '—';
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? '—' : d.toLocaleString('id-ID', { hour12: false });
};

// Escape any text that comes from the API or metrics before it goes into innerHTML.
export function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

// Stable color per entity: the first name seen takes the next categorical slot and keeps it.
const SLOTS = ['var(--series-1)', 'var(--series-2)', 'var(--series-3)', 'var(--series-4)'];
const assigned = new Map();
export function colorFor(name) {
  if (!assigned.has(name)) assigned.set(name, SLOTS[assigned.size % SLOTS.length]);
  return assigned.get(name);
}

/** Builds one chart series per key of a per-point map, e.g. { XENDIT: 3.2 }. */
export function seriesFrom(points, pick) {
  const names = new Set();
  for (const p of points) for (const k of Object.keys(pick(p) ?? {})) names.add(k);
  return [...names].sort().map((name) => ({
    name,
    color: colorFor(name),
    values: points.map((p) => ({ t: p.t, v: pick(p)?.[name] ?? null })),
  }));
}

/** One series from a scalar per point. */
export function scalarSeries(name, points, pick) {
  return { name, color: colorFor(name), values: points.map((p) => ({ t: p.t, v: pick(p) ?? null })) };
}
