import { renderChart } from '../chart.js';
import { kpi } from '../ui.js';
import { num, bytes, scalarSeries } from '../format.js';

export function render(root) {
  root.innerHTML = `
    <section class="kpis" id="kpis"></section>
    <section class="grid2">
      <div class="chart" id="c-msgs"></div>
      <div class="chart" id="c-outbox"></div>
      <div class="chart" id="c-bytes"></div>
    </section>
    <p class="note">Data broker berasal dari sampler API (setiap 10 detik). Outbox yang terus naik berarti
      worker tidak berhasil mengirim event ke NATS.</p>`;
}

export function update(root, state) {
  const latest = state.latest;
  const points = state.points;
  const pending = latest?.outboxPending ?? null;

  root.querySelector('#kpis').innerHTML = [
    kpi({
      label: 'Koneksi NATS',
      value: !latest?.brokerUpKnown ? '—' : latest.brokerUp ? 'UP' : 'DOWN',
      status: !latest?.brokerUpKnown ? 'neutral' : latest.brokerUp ? 'good' : 'critical',
      sub: 'API ke broker',
    }),
    kpi({ label: 'Pesan tersimpan', value: num(latest?.streamMessages, 0), sub: 'stream PAYMENTS' }),
    kpi({ label: 'Ukuran stream', value: bytes(latest?.streamBytes), sub: 'stream PAYMENTS' }),
    kpi({ label: 'Consumer', value: num(latest?.consumers, 0), sub: 'terpasang ke stream' }),
    kpi({
      label: 'Outbox menunggu',
      value: num(pending, 0),
      status: pending == null ? 'neutral' : pending > 1000 ? 'critical' : pending > 100 ? 'warning' : 'good',
      sub: 'belum dikirim worker',
    }),
  ].join('');

  renderChart(root.querySelector('#c-msgs'), {
    id: 'br-msgs', title: 'Pesan tersimpan di stream',
    series: [scalarSeries('Pesan', points, (p) => p.streamMessages)],
    format: (v) => v.toFixed(0),
  });
  renderChart(root.querySelector('#c-outbox'), {
    id: 'br-outbox', title: 'Outbox menunggu relay',
    series: [scalarSeries('Outbox', points, (p) => p.outboxPending)],
    format: (v) => v.toFixed(0),
  });
  renderChart(root.querySelector('#c-bytes'), {
    id: 'br-bytes', title: 'Ukuran stream (byte)',
    series: [scalarSeries('Ukuran', points, (p) => p.streamBytes)],
    format: (v) => bytes(v),
  });
}
