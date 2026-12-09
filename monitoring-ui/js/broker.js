// broker.js — kondisi broker NATS dari /metrics. Nama metrik sama dengan web/dashboard/js/derive.js.
import { fetchText } from './api.js';
import { esc, fmt, renderTable } from './ui.js';

// Prometheus text format → { nama: jumlah }. Sampel dengan nama sama dijumlahkan (label diabaikan).
export function parseMetrics(text) {
  const out = {};
  for (const line of text.split('\n')) {
    if (!line || line.startsWith('#')) continue;
    const m = line.match(/^([a-zA-Z_:][a-zA-Z0-9_:]*)(?:\{[^}]*\})?\s+(\S+)/);
    if (!m) continue;
    const v = Number(m[2]);
    if (!Number.isNaN(v)) out[m[1]] = (out[m[1]] ?? 0) + v;
  }
  return out;
}

const outboxTone = n => (n > 1000 ? 'critical' : n > 100 ? 'warn' : 'good');

export async function loadBroker(el) {
  const m = parseMetrics(await fetchText('/metrics'));
  const known = 'aggregator_broker_up' in m;
  const up = m.aggregator_broker_up >= 1;
  const pending = m.aggregator_outbox_pending;

  const rows = [
    {
      metrik: 'Koneksi NATS',
      nilai: !known ? '—' : up ? 'UP' : 'DOWN',
      tone: !known ? '' : up ? 'good' : 'critical',
      keterangan: 'API ke broker',
    },
    {
      metrik: 'Pesan tersimpan',
      nilai: fmt.num(m.aggregator_broker_stream_messages ?? 0),
      keterangan: 'stream PAYMENTS',
    },
    {
      metrik: 'Ukuran stream',
      nilai: fmt.bytes(m.aggregator_broker_stream_bytes),
      keterangan: 'stream PAYMENTS',
    },
    {
      metrik: 'Consumer',
      nilai: fmt.num(m.aggregator_broker_stream_consumers ?? 0),
      keterangan: 'terpasang ke stream',
    },
    {
      metrik: 'Outbox menunggu',
      nilai: fmt.num(pending ?? 0),
      tone: pending == null ? '' : outboxTone(pending),
      keterangan: 'belum dikirim worker',
    },
  ];

  renderTable(el, [
    { label: 'Metrik', key: 'metrik' },
    { label: 'Nilai', num: true, html: r => `<span class="badge ${esc(r.tone ?? '')}">${esc(r.nilai)}</span>` },
    { label: 'Keterangan', key: 'keterangan', muted: true },
  ], rows);
}
