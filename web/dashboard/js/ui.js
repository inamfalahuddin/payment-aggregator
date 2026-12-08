import { esc } from './format.js';

const BADGES = {
  good: ['●', 'Normal'],
  warning: ['▲', 'Perhatian'],
  critical: ['✖', 'Kritis'],
};

/** A headline number. Status is shown as icon + text, never color alone. */
export function kpi({ label, value, status = 'neutral', sub = '' }) {
  const badge = BADGES[status];
  return `<div class="kpi">
    <div class="label">${esc(label)}</div>
    <div class="value">${esc(value)}</div>
    <div class="meta">${badge ? `<span class="badge ${status}">${badge[0]} ${badge[1]}</span>` : ''}${sub ? `<span class="sub">${esc(sub)}</span>` : ''}</div>
  </div>`;
}
