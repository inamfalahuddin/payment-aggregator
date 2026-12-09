// Entry point: hash routing, the metrics poll, and the top-bar controls.
import { createMonitor } from './monitor.js';
import { getAdminRole, setAdminRole } from './api.js';
import * as monitoring from './pages/monitoring.js';
import * as transaksi from './pages/transaksi.js';
import * as logs from './pages/logs.js';
import * as vendor from './pages/vendor.js';
import * as channel from './pages/channel.js';
import * as merchants from './pages/merchants.js';

const PAGES = { monitoring, transaksi, merchants, logs, vendor, channel };
// Tautan lama tetap berfungsi: Ikhtisar dan Broker sekarang ada di halaman Monitoring.
const ALIASES = { ikhtisar: 'monitoring', broker: 'monitoring' };
const root = document.getElementById('page');
const statusEl = document.getElementById('status');
const roleEl = document.getElementById('role');
const themeEl = document.getElementById('theme');

let current = null;
let currentName = null;

const monitor = createMonitor({
  onUpdate: (state) => {
    if (state.error) {
      statusEl.className = 'status critical';
      statusEl.textContent = `✖ Metrik tidak terbaca: ${state.error}`;
    } else if (state.lastOk) {
      statusEl.className = 'status good';
      statusEl.textContent = '● Diperbarui baru saja';
    }
    current?.update?.(root, state);
  },
});

function route() {
  const requested = location.hash.replace(/^#\/?/, '') || 'monitoring';
  const name = PAGES[requested] ? requested : (ALIASES[requested] ?? 'monitoring');
  if (name === currentName) return;
  current?.destroy?.();
  currentName = name;
  current = PAGES[name];
  root.innerHTML = '';
  current.render(root);
  current.update?.(root, monitor.state);
  document.querySelectorAll('nav a').forEach((a) => a.classList.toggle('active', a.dataset.page === name));
}

roleEl.value = getAdminRole();
roleEl.addEventListener('change', () => setAdminRole(roleEl.value.trim() || 'ADMIN'));

const storedTheme = localStorage.getItem('pa-theme') ?? 'system';
themeEl.value = storedTheme;
applyTheme(storedTheme);
themeEl.addEventListener('change', () => {
  localStorage.setItem('pa-theme', themeEl.value);
  applyTheme(themeEl.value);
});

document.getElementById('logout').addEventListener('click', async () => {
  await fetch('/dashboard/logout', { method: 'POST', credentials: 'same-origin' }).catch(() => {});
  location.replace('/dashboard/login');
});

function applyTheme(theme) {
  if (theme === 'system') document.documentElement.removeAttribute('data-theme');
  else document.documentElement.setAttribute('data-theme', theme);
}

window.addEventListener('hashchange', route);
route();
monitor.start();
