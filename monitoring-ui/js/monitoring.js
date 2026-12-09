// monitoring.js — halaman Monitoring: Ikhtisar (ringkasan transaksi per channel) dan Broker NATS.
// Sumber: GET /v1/admin/transactions/summary dan /metrics.
import { api } from './api.js';
import { fmt, badge, renderKpis, renderTable, setMessage } from './ui.js';
import { loadBroker } from './broker.js';
import { renderHeader } from './layout.js';

renderHeader('monitoring');

const $ = id => document.getElementById(id);
const BROKER_POLL_MS = 10_000;

// Success rate: ≥95 normal, ≥80 perlu perhatian, selain itu kritis
const rateTone = p => (p >= 95 ? 'good' : p >= 80 ? 'warn' : 'critical');

async function loadSummary() {
  try {
    const s = await api('/transactions/summary', { window: $('f-window').value });
    const t = s.totals;
    const windowText = $('f-window').selectedOptions[0].textContent;

    renderKpis($('kpis'), [
      { label: 'Total transaksi', value: fmt.num(t.total), sub: `rentang ${windowText}` },
      {
        label: 'Sukses', value: fmt.num(t.success), sub: 'success rate',
        badge: { tone: rateTone(t.success_rate_pct), text: fmt.pct(t.success_rate_pct) },
      },
      {
        label: 'Pending', value: fmt.num(t.pending),
        ...(t.pending > 0 && { badge: { tone: 'warn', text: 'Cek' } }),
      },
      {
        label: 'Gagal', value: fmt.num(t.failed),
        ...(t.failed > 0 && { badge: { tone: 'critical', text: 'Cek' } }),
      },
      { label: 'GMV sukses', value: fmt.rupiah(t.gmv_success), sub: `fee ${fmt.rupiah(t.fee_success)}` },
      { label: 'Refund', value: fmt.rupiah(t.refunded_amount) },
    ]);

    renderTable($('channel-table'), [
      { label: 'Channel', key: 'channel' },
      { label: 'Total', num: true, html: r => fmt.num(r.total) },
      { label: 'Sukses', num: true, html: r => fmt.num(r.success) },
      { label: 'Pending', num: true, html: r => fmt.num(r.pending) },
      { label: 'Gagal', num: true, html: r => fmt.num(r.failed) },
      { label: 'Success rate', num: true, html: r => badge(rateTone(r.success_rate_pct), fmt.pct(r.success_rate_pct)) },
      { label: 'GMV sukses', num: true, html: r => fmt.rupiah(r.gmv_success) },
      { label: 'Fee sukses', num: true, html: r => fmt.rupiah(r.fee_success) },
    ], s.channels, { empty: 'Tidak ada transaksi di rentang ini' });

    setMessage($('msg-channel'));
  } catch (err) {
    setMessage($('msg-channel'), err.message);
  }
}

async function refreshBroker() {
  try {
    await loadBroker($('broker-table'));
    setMessage($('msg-broker'));
  } catch (err) {
    setMessage($('msg-broker'), `Metrik broker gagal dimuat: ${err.message}`);
  }
}

$('f-window').onchange = loadSummary;
$('reload').onclick = () => { loadSummary(); refreshBroker(); };

loadSummary();
refreshBroker();
setInterval(refreshBroker, BROKER_POLL_MS);
