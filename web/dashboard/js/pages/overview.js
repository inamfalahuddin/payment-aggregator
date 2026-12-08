import { renderChart } from '../chart.js';
import { kpi } from '../ui.js';
import { num, pct, ms, seriesFrom, scalarSeries } from '../format.js';

export function render(root) {
  root.innerHTML = `
    <section class="kpis" id="kpis"></section>
    <section class="grid2">
      <div class="chart" id="c-rps"></div>
      <div class="chart" id="c-err"></div>
      <div class="chart" id="c-p95"></div>
      <div class="chart" id="c-failover"></div>
    </section>`;
}

export function update(root, state) {
  const latest = state.latest;
  const points = state.points;
  const vendorTotal = latest ? Object.keys(latest.vendorHealthy).length : 0;
  const vendorHealthy = latest ? Object.values(latest.vendorHealthy).filter((v) => v >= 1).length : 0;
  const errStatus = latest?.errPct == null ? 'neutral' : latest.errPct > 5 ? 'critical' : latest.errPct > 1 ? 'warning' : 'good';
  const latStatus = latest?.p95ms == null ? 'neutral' : latest.p95ms > 1000 ? 'critical' : latest.p95ms > 500 ? 'warning' : 'good';
  const brokerStatus = !latest?.brokerUpKnown ? 'neutral' : latest.brokerUp ? 'good' : 'critical';

  root.querySelector('#kpis').innerHTML = [
    kpi({ label: 'Request / detik', value: num(latest?.rps), sub: 'semua endpoint' }),
    kpi({ label: 'Error 5xx', value: pct(latest?.errPct), status: errStatus, sub: 'dari request' }),
    kpi({ label: 'Latensi p95', value: ms(latest?.p95ms), status: latStatus, sub: 'jendela terakhir' }),
    kpi({
      label: 'Vendor sehat',
      value: vendorTotal ? `${vendorHealthy} / ${vendorTotal}` : '—',
      status: vendorTotal && vendorHealthy < vendorTotal ? 'warning' : vendorTotal ? 'good' : 'neutral',
      sub: 'routing channel',
    }),
    kpi({
      label: 'Broker NATS',
      value: !latest?.brokerUpKnown ? '—' : latest.brokerUp ? 'UP' : 'DOWN',
      status: brokerStatus,
      sub: 'JetStream',
    }),
  ].join('');

  renderChart(root.querySelector('#c-rps'), {
    id: 'ov-rps', title: 'Request per detik',
    series: [scalarSeries('Request/detik', points, (p) => p.rps)],
    format: (v) => v.toFixed(1),
  });
  renderChart(root.querySelector('#c-err'), {
    id: 'ov-err', title: 'Error 5xx (%)',
    series: [scalarSeries('Error 5xx', points, (p) => p.errPct)],
    format: (v) => `${v.toFixed(1)}%`,
  });
  renderChart(root.querySelector('#c-p95'), {
    id: 'ov-p95', title: 'Latensi p95 (ms)',
    series: [scalarSeries('p95', points, (p) => p.p95ms)],
    format: (v) => v.toFixed(0),
  });
  renderChart(root.querySelector('#c-failover'), {
    id: 'ov-failover', title: 'Failover per detik, per channel',
    series: seriesFrom(points, (p) => p.failoverPs),
    format: (v) => v.toFixed(3),
    empty: 'Belum ada failover — semua channel berjalan normal',
  });
}
