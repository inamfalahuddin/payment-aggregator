// Hand-written SVG line chart: one y-axis, gaps for missing values, hover
// crosshair and tooltip, direct end-of-line labels, a legend for 2+ series,
// and a table view as the non-color fallback.
import { esc, clock } from './format.js';

const W = 640;
const PAD = { l: 52, r: 64, t: 12, b: 24 };
const tableMode = new Set(); // chart ids currently shown as a table

/** Round step (1, 2 or 5 times a power of ten) at or above v. */
export function niceUnit(v) {
  if (!(v > 0)) return 0.25;
  const pow = 10 ** Math.floor(Math.log10(v));
  const n = v / pow;
  return (n <= 1 ? 1 : n <= 2 ? 2 : n <= 5 ? 5 : 10) * pow;
}

/**
 * Nudges end-of-line labels apart so converging lines stay readable, and keeps
 * the stack inside the plot. items: [{y, ...}] in any order; returns sorted copies.
 */
export function layoutEndLabels(items, minGap, bottom) {
  const out = items.map((i) => ({ ...i })).sort((a, b) => a.y - b.y);
  for (let i = 1; i < out.length; i++) {
    if (out[i].y - out[i - 1].y < minGap) out[i].y = out[i - 1].y + minGap;
  }
  for (let i = out.length - 1; i >= 0; i--) {
    const max = i === out.length - 1 ? bottom : out[i + 1].y - minGap;
    if (out[i].y > max) out[i].y = max;
  }
  return out;
}

function nearest(values, t) {
  let best = null;
  let bestDist = Infinity;
  for (const p of values) {
    const d = Math.abs(p.t - t);
    if (d < bestDist) {
      best = p;
      bestDist = d;
    }
  }
  return best;
}

/**
 * @param {HTMLElement} el container; its contents are replaced
 * @param {{id:string,title:string,series:object[],format?:Function,height?:number,empty?:string}} opts
 */
export function renderChart(el, opts) {
  const { id, title, series = [], format = (v) => v.toFixed(2), height = 200, empty = 'Belum ada data' } = opts;
  const innerW = W - PAD.l - PAD.r;
  const innerH = height - PAD.t - PAD.b;
  const allT = series.flatMap((s) => s.values.map((p) => p.t));
  const tMin = allT.length ? Math.min(...allT) : 0;
  const tMax = allT.length ? Math.max(...allT) : 1;
  const span = tMax > tMin ? tMax - tMin : 1;
  const hasData = series.some((s) => s.values.some((p) => p.v != null));
  const maxV = Math.max(0, ...series.flatMap((s) => s.values.map((p) => p.v ?? 0)));
  const vMax = niceUnit(maxV / 4) * 4; // four equal steps, round tick values
  const x = (t) => PAD.l + ((t - tMin) / span) * innerW;
  const y = (v) => PAD.t + (1 - v / vMax) * innerH;
  const table = tableMode.has(id);
  const lastOf = (s) => {
    for (let i = s.values.length - 1; i >= 0; i--) if (s.values[i].v != null) return s.values[i].v;
    return null;
  };

  const legend = series.length >= 2
    ? `<ul class="legend">${series.map((s) => {
        const l = lastOf(s);
        return `<li><span class="swatch" style="background:${s.color}"></span>${esc(s.name)} <strong>${l == null ? '—' : esc(format(l))}</strong></li>`;
      }).join('')}</ul>`
    : '';

  let body;
  if (!hasData) {
    body = `<p class="empty">${esc(empty)}</p>`;
  } else if (table) {
    const lookups = series.map((s) => new Map(s.values.map((p) => [p.t, p.v])));
    const rows = (series[0].values.slice(-12).reverse()).map((row) =>
      `<tr><td>${clock(row.t)}</td>${series.map((_, i) => {
        const v = lookups[i].get(row.t);
        return `<td>${v == null ? '—' : esc(format(v))}</td>`;
      }).join('')}</tr>`).join('');
    body = `<div class="table-wrap"><table><thead><tr><th>Waktu</th>${series.map((s) => `<th>${esc(s.name)}</th>`).join('')}</tr></thead><tbody>${rows}</tbody></table></div>`;
  } else {
    const pathFor = (values) => {
      let d = '';
      let pen = false;
      for (const p of values) {
        if (p.v == null) {
          pen = false;
          continue;
        }
        d += `${pen ? 'L' : 'M'}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)} `;
        pen = true;
      }
      return d.trim();
    };
    const grid = [0, 0.25, 0.5, 0.75, 1].map((f) => vMax * f);
    const labels = layoutEndLabels(
      series.filter((s) => lastOf(s) != null).map((s) => ({ name: s.name, v: lastOf(s), y: y(lastOf(s)) })),
      12,
      PAD.t + innerH + 4,
    );
    body = `<div class="plot"><svg viewBox="0 0 ${W} ${height}" role="img" aria-label="${esc(title)}">
      ${grid.map((v) => `<line x1="${PAD.l}" x2="${W - PAD.r}" y1="${y(v)}" y2="${y(v)}" class="grid"/>
        <text x="${PAD.l - 6}" y="${y(v) + 4}" class="axis" text-anchor="end">${esc(format(v))}</text>`).join('')}
      ${series.map((s) => `<path d="${pathFor(s.values)}" class="line" style="stroke:${s.color}" fill="none"/>`).join('')}
      ${labels.map((l) => `<text x="${W - PAD.r + 6}" y="${l.y + 4}" class="direct">${esc(format(l.v))}</text>`).join('')}
      <line class="crosshair" x1="0" x2="0" y1="${PAD.t}" y2="${PAD.t + innerH}" style="display:none"/>
    </svg><div class="tooltip" style="display:none"></div></div>`;
  }

  el.innerHTML = `<header class="chart-head"><h3>${esc(title)}</h3>
    <button class="link" type="button" aria-pressed="${table}">${table ? 'Grafik' : 'Tabel'}</button></header>
    ${legend}${body}`;
  el.querySelector('button.link').addEventListener('click', () => {
    if (table) tableMode.delete(id);
    else tableMode.add(id);
    renderChart(el, opts);
  });

  const svg = el.querySelector('svg');
  if (hasData && !table && svg) {
    const cross = svg.querySelector('.crosshair');
    const tip = el.querySelector('.tooltip');
    const ref = series.find((s) => s.values.length);
    svg.addEventListener('pointermove', (e) => {
      const r = svg.getBoundingClientRect();
      const xv = ((e.clientX - r.left) / r.width) * W;
      const t = tMin + ((xv - PAD.l) / innerW) * span;
      const near = ref ? nearest(ref.values, t) : null;
      if (!near) return;
      const xx = x(near.t);
      cross.setAttribute('x1', xx);
      cross.setAttribute('x2', xx);
      cross.style.display = '';
      tip.style.display = '';
      tip.style.left = `${(xx / W) * 100}%`;
      tip.innerHTML = `<div class="tt-time">${clock(near.t)}</div>` + series.map((s) => {
        const p = nearest(s.values, near.t);
        return `<div class="tt-row"><span class="swatch" style="background:${s.color}"></span>${esc(s.name)}: <strong>${p?.v == null ? '—' : esc(format(p.v))}</strong></div>`;
      }).join('');
    });
    svg.addEventListener('pointerleave', () => {
      cross.style.display = 'none';
      tip.style.display = 'none';
    });
  }
}
