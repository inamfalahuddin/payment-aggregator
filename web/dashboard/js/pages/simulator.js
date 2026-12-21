// Simulator QRIS: daftar QR dari mock DOKU, dengan tombol Bayar dan Gagal untuk
// mensimulasikan pelanggan yang membayar. Hanya untuk development.
import { renderTable } from '../table.js';
import { esc, money, when } from '../format.js';
import {
  getMockUrl, setMockUrl, normalizeBase, statusView, canChange, qrUrl,
  listQRIS, payQRIS, failQRIS,
} from '../simulator.js';

const POLL_MS = 2000;
let timer = null;
let root = null;
let listEl = null;
let detailEl = null;
let msgEl = null;
let baseInput = null;
let rows = [];
let selected = null;
let shownKey = '';

export function render(r) {
  root = r;
  root.innerHTML = `
    <section class="card">
      <header><h2>Simulator pembayaran QRIS</h2><button class="secondary" type="button" id="sim-reload">Muat ulang</button></header>
      <p class="note">Mock DOKU, hanya untuk development. Tombol Bayar mensimulasikan pelanggan yang scan QR. Callback ke merchant dikirim worker setelah status berubah, jadi tunggu sampai reconciliation berjalan.</p>
      <div class="toolbar">
        <label>URL mock <input id="sim-base" size="28" value="${esc(getMockUrl())}"></label>
        <button class="secondary" type="button" id="sim-save">Simpan URL</button>
      </div>
      <p class="msg error" id="sim-msg"></p>
    </section>
    <section class="grid2">
      <section class="card"><div id="sim-list"></div></section>
      <section class="card" id="sim-detail"><p class="muted">Pilih satu transaksi di kiri.</p></section>
    </section>`;
  listEl = root.querySelector('#sim-list');
  detailEl = root.querySelector('#sim-detail');
  msgEl = root.querySelector('#sim-msg');
  baseInput = root.querySelector('#sim-base');

  root.querySelector('#sim-reload').addEventListener('click', load);
  root.querySelector('#sim-save').addEventListener('click', saveBase);
  listEl.addEventListener('click', onPick);
  detailEl.addEventListener('click', onAct);

  selected = null;
  shownKey = '';
  load();
  timer = setInterval(load, POLL_MS);
}

export function destroy() {
  clearInterval(timer);
  timer = null;
  root = null;
  rows = [];
  selected = null;
}

function saveBase() {
  try {
    setMockUrl(baseInput.value);
    load();
  } catch (err) {
    say(err.message, true);
  }
}

function currentBase() {
  return normalizeBase(baseInput.value);
}

async function load() {
  let base;
  try {
    base = currentBase();
  } catch (err) {
    say(err.message, true);
    return;
  }
  try {
    rows = await listQRIS(base);
    // A success line from an action stays until the next action; only an error is cleared here.
    if (msgEl.classList.contains('error')) say('');
    drawList();
    drawDetail(true);
  } catch (err) {
    rows = [];
    drawList();
    say(`Mock tidak terjangkau di ${base} (${err.message}). Jalankan "make up-mock", dan pastikan MOCK_DOKU_CORS_ORIGINS memuat origin dashboard ini.`, true);
  }
}

function drawList() {
  renderTable(listEl, [
    { label: 'Partner ref', key: 'partnerReferenceNo' },
    { label: 'Nominal', html: (r) => esc(money(Number(r.amount?.value))) , num: true },
    { label: 'Status', html: (r) => {
      const v = statusView(r.latestTransactionStatus);
      return `<span class="badge ${v.cls}">${esc(v.label)}</span>`;
    } },
    { label: 'Kedaluwarsa', html: (r) => esc(when(r.expiresAt)), muted: true },
  ], rows, {
    empty: 'Belum ada QRIS. Buat pembayaran lewat aggregator dulu.',
    rowId: (r) => r.partnerReferenceNo,
  });
  for (const tr of listEl.querySelectorAll('tr[data-id]')) {
    tr.classList.toggle('active', tr.dataset.id === selected);
  }
}

function onPick(e) {
  const tr = e.target.closest('tr[data-id]');
  if (!tr) return;
  selected = tr.dataset.id;
  drawList();
  drawDetail(false);
}

// Panel QR digambar ulang hanya saat pilihan atau status berubah, supaya gambar
// tidak dimuat ulang tiap polling.
function drawDetail(fromPoll) {
  const tx = rows.find((r) => r.partnerReferenceNo === selected);
  if (!tx) {
    detailEl.innerHTML = '<p class="muted">Pilih satu transaksi di kiri.</p>';
    shownKey = '';
    return;
  }
  const key = `${tx.partnerReferenceNo}|${tx.latestTransactionStatus}`;
  if (fromPoll && key === shownKey) return;
  shownKey = key;

  const v = statusView(tx.latestTransactionStatus);
  const open = canChange(tx.latestTransactionStatus);
  const base = currentBase();
  detailEl.innerHTML = `
    <header><h2>${esc(tx.partnerReferenceNo)}</h2><span class="badge ${v.cls}">${esc(v.label)}</span></header>
    <img alt="QR QRIS" width="260" height="260" src="${esc(qrUrl(base, tx.partnerReferenceNo))}" style="display:block;margin:0 auto">
    <p class="note">${open ? 'Menunggu pembayaran.' : 'Status sudah final, tidak bisa diubah lagi.'}</p>
    <div class="actions">
      <button class="primary" type="button" data-act="pay" data-ref="${esc(tx.partnerReferenceNo)}" ${open ? '' : 'disabled'}>Bayar</button>
      <button class="danger" type="button" data-act="fail" data-ref="${esc(tx.partnerReferenceNo)}" ${open ? '' : 'disabled'}>Gagal</button>
    </div>`;
}

// say shows a status line. load() clears the line, so the action message is set after it.
function say(text, isError = false) {
  msgEl.className = isError ? 'msg error' : 'msg';
  msgEl.textContent = text;
}

async function onAct(e) {
  const btn = e.target.closest('button[data-act]');
  if (!btn) return;
  btn.disabled = true;
  try {
    const base = currentBase();
    if (btn.dataset.act === 'pay') {
      await payQRIS(base, btn.dataset.ref);
      await load();
      say('Pembayaran disimulasikan. Callback dikirim setelah worker memperbarui status.');
    } else {
      await failQRIS(base, btn.dataset.ref);
      await load();
      say('QR ditandai gagal.');
    }
  } catch (err) {
    say(err.message, true);
    btn.disabled = false;
  }
}
