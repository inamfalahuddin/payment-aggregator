import { esc } from '../format.js';
import { listChannels, saveChannel, deleteChannel, vendorHealth } from '../api.js';
import { openDialog } from '../dialog.js';

// The editor keeps its own state and is only re-rendered on user actions, so
// the 5-second metrics poll never wipes what the operator is typing.
let channels = [];
let vendors = [];
let draft = null;
let lastState = null;
let root = null;
let listEl = null;
let editorEl = null;
let msgEl = null;

export function render(r) {
  root = r;
  draft = null;
  root.innerHTML = `
    <section class="layout">
      <div class="card">
        <header><h2>Channel</h2><button class="primary" type="button" id="new">+ Channel baru</button></header>
        <p id="msg"></p>
        <div id="list"></div>
      </div>
      <div id="editor"></div>
    </section>`;
  listEl = root.querySelector('#list');
  editorEl = root.querySelector('#editor');
  msgEl = root.querySelector('#msg');
  root.querySelector('#new').addEventListener('click', () => {
    draft = { isNew: true, code: '', name: '', enabled: true, vendors: [] };
    msg('', '');
    renderEditor();
  });
  listEl.addEventListener('click', (e) => {
    const tr = e.target.closest('tr[data-code]');
    if (tr) edit(tr.dataset.code);
  });
  editorEl.addEventListener('click', onEditorClick);
  editorEl.addEventListener('input', onEditorInput);
  editorEl.addEventListener('change', onEditorInput);
  load();
}

export function destroy() {
  root = null;
}

export function update(r, state) {
  lastState = state;
  if (listEl) drawList();
}

function msg(text, kind) {
  msgEl.className = kind;
  msgEl.textContent = text;
}

async function load() {
  try {
    const [c, v] = await Promise.all([listChannels(), vendorHealth()]);
    channels = c;
    vendors = v.map((x) => x.vendor);
    drawList();
  } catch (err) {
    msg(`${err.message} — periksa IP dan peran admin di kanan atas.`, 'error');
  }
}

function drawList() {
  const failover = lastState?.latest?.failoverPs ?? {};
  listEl.innerHTML = `<table>
    <thead><tr><th>Kode</th><th>Vendor (prioritas)</th><th>Status</th><th>Failover/mnt</th></tr></thead>
    <tbody>${channels.map((ch) => {
      const vs = [...ch.vendors].sort((a, b) => a.priority - b.priority);
      const fo = failover[ch.code];
      return `<tr class="clickable" data-code="${esc(ch.code)}">
        <td><strong>${esc(ch.code)}</strong><div class="muted">${esc(ch.name)}</div></td>
        <td>${vs.map((v) => `${v.priority}. ${esc(v.vendor_code)}${v.enabled ? '' : ' (nonaktif)'}`).join(' → ') || '—'}</td>
        <td><span class="badge ${ch.enabled ? 'good' : 'muted'}">${ch.enabled ? '● Aktif' : '○ Nonaktif'}</span></td>
        <td>${fo == null ? '—' : (fo * 60).toFixed(2)}</td>
      </tr>`;
    }).join('') || '<tr><td colspan="4" class="muted">Belum ada channel. Channel tanpa konfigurasi memakai vendor default.</td></tr>'}</tbody>
  </table>`;
}

function edit(code) {
  const ch = channels.find((c) => c.code === code);
  if (!ch) return;
  draft = {
    isNew: false,
    code: ch.code,
    name: ch.name,
    enabled: ch.enabled,
    vendors: [...ch.vendors].sort((a, b) => a.priority - b.priority).map((v) => ({ vendor_code: v.vendor_code, enabled: v.enabled })),
  };
  msg('', '');
  renderEditor();
}

function renderEditor() {
  if (!draft) {
    editorEl.innerHTML = '';
    return;
  }
  const available = vendors.filter((c) => !draft.vendors.some((v) => v.vendor_code === c));
  editorEl.innerHTML = `<div class="card">
    <header><h2>${draft.isNew ? 'Channel baru' : `Edit ${esc(draft.code)}`}</h2>
      <button class="secondary" type="button" data-act="close">Tutup</button></header>
    <label class="field">Kode channel
      <input data-field="code" value="${esc(draft.code)}" ${draft.isNew ? '' : 'disabled'} placeholder="contoh: VA_BCA" />
    </label>
    <label class="field">Nama
      <input data-field="name" value="${esc(draft.name)}" maxlength="64" placeholder="contoh: BCA Virtual Account" />
    </label>
    <label class="check"><input data-field="enabled" type="checkbox" ${draft.enabled ? 'checked' : ''} /> Channel aktif</label>
    <h3>Urutan vendor</h3>
    <p class="muted small">Atas = prioritas 1 (dicoba pertama). Jika vendor tidak sehat, pembayaran pindah ke vendor berikutnya.</p>
    <ol class="vendors">${draft.vendors.map((v, i) => `<li>
        <span class="rank">${i + 1}</span>
        <span class="vcode">${esc(v.vendor_code)}</span>
        <label class="check"><input data-vendor-enabled="${i}" type="checkbox" ${v.enabled ? 'checked' : ''} /> aktif</label>
        <button class="secondary" type="button" data-act="up" data-i="${i}" ${i === 0 ? 'disabled' : ''} aria-label="Naikkan">↑</button>
        <button class="secondary" type="button" data-act="down" data-i="${i}" ${i === draft.vendors.length - 1 ? 'disabled' : ''} aria-label="Turunkan">↓</button>
        <button class="danger" type="button" data-act="remove" data-i="${i}" aria-label="Hapus">✕</button>
      </li>`).join('') || '<li class="muted">Belum ada vendor di channel ini.</li>'}</ol>
    <div class="add"><select data-field="add"><option value="">+ Tambah vendor…</option>${available.map((c) => `<option value="${esc(c)}">${esc(c)}</option>`).join('')}</select></div>
    <p class="error" id="editor-msg"></p>
    <div class="editor-footer">
      ${draft.isNew ? '<span></span>' : '<button class="danger" type="button" data-act="delete">Hapus channel</button>'}
      <button class="primary" type="button" data-act="save">Simpan</button>
    </div>
  </div>`;
}

function editorMsg(text) {
  const el = editorEl.querySelector('#editor-msg');
  if (el) el.textContent = text;
}

function onEditorInput(e) {
  if (!draft) return;
  const t = e.target;
  if (t.dataset.field === 'code') draft.code = t.value;
  else if (t.dataset.field === 'name') draft.name = t.value;
  else if (t.dataset.field === 'enabled') draft.enabled = t.checked;
  else if (t.dataset.vendorEnabled !== undefined) draft.vendors[Number(t.dataset.vendorEnabled)].enabled = t.checked;
  else if (t.dataset.field === 'add' && t.value) {
    if (!draft.vendors.some((v) => v.vendor_code === t.value)) draft.vendors.push({ vendor_code: t.value, enabled: true });
    renderEditor();
  }
}

async function onEditorClick(e) {
  const btn = e.target.closest('button[data-act]');
  if (!btn || !draft) return;
  const act = btn.dataset.act;
  const i = Number(btn.dataset.i);
  if (act === 'close') {
    draft = null;
    renderEditor();
  } else if (act === 'up' || act === 'down') {
    const j = act === 'up' ? i - 1 : i + 1;
    if (j < 0 || j >= draft.vendors.length) return;
    [draft.vendors[i], draft.vendors[j]] = [draft.vendors[j], draft.vendors[i]];
    renderEditor();
  } else if (act === 'remove') {
    draft.vendors.splice(i, 1);
    renderEditor();
  } else if (act === 'save') {
    await save();
  } else if (act === 'delete') {
    await remove();
  }
}

async function save() {
  const code = draft.code.trim().toUpperCase();
  try {
    const saved = await saveChannel(code, {
      name: draft.name,
      enabled: draft.enabled,
      // Priority follows list order: the first vendor is priority 1.
      vendors: draft.vendors.map((v, i) => ({ vendor_code: v.vendor_code, priority: i + 1, enabled: v.enabled })),
    });
    draft = null;
    renderEditor();
    msg(`Channel ${saved.code} tersimpan.`, 'ok');
    await load();
  } catch (err) {
    editorMsg(err.message);
  }
}

async function remove() {
  const ok = await openDialog({
    title: `Hapus channel ${draft.code}?`,
    message: 'Transaksi lama tetap tersimpan.',
    confirmLabel: 'Hapus',
    danger: true,
  });
  if (ok === null) return;
  try {
    await deleteChannel(draft.code);
    msg(`Channel ${draft.code} dihapus.`, 'ok');
    draft = null;
    renderEditor();
    await load();
  } catch (err) {
    editorMsg(err.message);
  }
}
