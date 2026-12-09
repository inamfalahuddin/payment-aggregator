// Dialog konfirmasi bersama. Dipakai setiap aksi yang mengubah status atau uang
// (cancel QR, refund, hapus channel). Ini satu-satunya dialog konfirmasi di dashboard.
//
//   const values = await openDialog({
//     title: 'Refund transaksi?',
//     message: 'Dana dikembalikan ke pelanggan.',
//     confirmLabel: 'Refund',
//     danger: true,
//     fields: [{ name: 'amount', label: 'Jumlah (IDR)', type: 'number', value: 15000, min: 1, max: 15000, required: true }],
//     onConfirm: (values) => adminPost(...), // opsional: dialog tetap terbuka sampai onConfirm selesai
//   });
//   if (values === null) return; // dibatalkan
//
// Tanpa onConfirm, dialog langsung tertutup dan resolve dengan nilai field.
// Dengan onConfirm, dialog menampilkan "Memproses…" lalu:
//   - bila onConfirm berhasil, dialog tertutup dan resolve dengan nilai field;
//   - bila onConfirm melempar error, pesan error tampil di dalam dialog dan dialog tetap terbuka.
// Resolve null bila dibatalkan (tombol Batal, Esc sebelum kirim).
import { esc } from './format.js';

function fieldHtml(f) {
  const attrs = [
    `name="${esc(f.name)}"`,
    `type="${f.type === 'number' ? 'number' : 'text'}"`,
    `value="${esc(f.value ?? '')}"`,
    f.min !== undefined ? `min="${Number(f.min)}"` : '',
    f.max !== undefined ? `max="${Number(f.max)}"` : '',
  ].filter(Boolean).join(' ');
  return `<label class="dialog-field">${esc(f.label)}<input ${attrs} /></label>`;
}

// Membaca satu field dan memeriksa aturannya. Mengembalikan { value } atau { error }.
function readField(f, raw) {
  const text = raw.trim();
  if (f.required && text === '') return { error: `${f.label} wajib diisi.` };
  if (f.type !== 'number') return { value: text };
  if (text === '') return { value: null };
  const n = Number(text);
  if (!Number.isInteger(n)) return { error: `${f.label} harus bilangan bulat.` };
  if (f.min !== undefined && n < f.min) return { error: `${f.label} minimal ${f.min}.` };
  if (f.max !== undefined && n > f.max) return { error: `${f.label} maksimal ${f.max}.` };
  return { value: n };
}

export function openDialog({ title, message = '', confirmLabel = 'Konfirmasi', danger = false, fields = [], onConfirm }) {
  return new Promise((resolve) => {
    const dlg = document.createElement('dialog');
    dlg.className = 'confirm-dialog';
    dlg.innerHTML = `
      <form novalidate>
        <h3>${esc(title)}</h3>
        ${message ? `<p class="muted">${esc(message)}</p>` : ''}
        ${fields.map(fieldHtml).join('')}
        <p class="msg error" data-role="error" role="alert"></p>
        <div class="dialog-actions">
          <button type="button" class="secondary" data-role="cancel">Batal</button>
          <button type="submit" class="${danger ? 'danger' : 'primary'}" data-role="confirm">${esc(confirmLabel)}</button>
        </div>
      </form>`;
    document.body.append(dlg);

    const form = dlg.querySelector('form');
    const errorEl = dlg.querySelector('[data-role="error"]');
    const cancelBtn = dlg.querySelector('[data-role="cancel"]');
    const confirmBtn = dlg.querySelector('[data-role="confirm"]');
    let done = false;
    let busy = false;

    const finish = (result) => {
      if (done) return;
      done = true;
      dlg.close();
      dlg.remove();
      resolve(result);
    };

    const setBusy = (on) => {
      busy = on;
      cancelBtn.disabled = on;
      confirmBtn.disabled = on;
      confirmBtn.textContent = on ? 'Memproses…' : confirmLabel;
    };

    dlg.addEventListener('cancel', (e) => {
      e.preventDefault(); // Esc ditangani di sini; saat sedang memproses, Esc diabaikan
      if (!busy) finish(null);
    });
    cancelBtn.addEventListener('click', () => finish(null));

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      if (busy) return;
      errorEl.textContent = '';
      const result = {};
      for (const f of fields) {
        const { value, error } = readField(f, form.elements[f.name].value);
        if (error) {
          errorEl.textContent = error;
          return; // dialog tetap terbuka sampai input benar
        }
        result[f.name] = value;
      }
      if (!onConfirm) {
        finish(result);
        return;
      }
      setBusy(true);
      try {
        await onConfirm(result);
        finish(result);
      } catch (err) {
        setBusy(false);
        errorEl.textContent = err.message || 'Aksi gagal.';
      }
    });

    dlg.showModal();
    (form.querySelector('input') ?? confirmBtn).focus();
  });
}

// Dialog info, hanya baca dan ditutup. Dipakai untuk menampilkan respons vendor.
// `html` harus sudah di-escape oleh pemanggil (esc dari format.js). Resolve saat ditutup.
//
//   await openInfoDialog({ title: 'Respons vendor', html: `<pre>${esc(body)}</pre>` });
export function openInfoDialog({ title, html }) {
  return new Promise((resolve) => {
    const dlg = document.createElement('dialog');
    dlg.className = 'confirm-dialog info-dialog';
    dlg.innerHTML = `
      <div>
        <h3>${esc(title)}</h3>
        <div class="info-body">${html}</div>
        <div class="dialog-actions">
          <button type="button" class="secondary" data-role="close">Tutup</button>
        </div>
      </div>`;
    document.body.append(dlg);
    dlg.querySelector('[data-role="close"]').addEventListener('click', () => dlg.close());
    dlg.addEventListener('close', () => {
      dlg.remove();
      resolve();
    });
    dlg.showModal();
    dlg.querySelector('[data-role="close"]').focus();
  });
}
