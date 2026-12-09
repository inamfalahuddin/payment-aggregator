// layout.js — header bersama untuk semua halaman monitoring.
import { initTheme } from './ui.js';

const PAGES = [
  { id: 'monitoring', href: 'monitoring.html', label: 'Monitoring' },
  { id: 'transaksi', href: 'transaksi.html', label: 'Transaksi' },
  { id: 'logs', href: 'logs.html', label: 'Log request' },
];

// Pasang header di awal <body>. active = id halaman yang sedang dibuka.
export function renderHeader(active) {
  const links = PAGES
    .map(p => `<a href="${p.href}"${p.id === active ? ' class="active" aria-current="page"' : ''}>${p.label}</a>`)
    .join('');

  document.body.insertAdjacentHTML('afterbegin', `
  <header class="top">
    <div class="brand"><strong>Payment Aggregator</strong><span class="muted">Monitoring</span></div>
    <nav>${links}</nav>
    <div class="tools">
      <select id="theme" aria-label="Tema">
        <option value="system">Sistem</option>
        <option value="light">Terang</option>
        <option value="dark">Gelap</option>
      </select>
      <button type="button" class="logout">Keluar</button>
    </div>
  </header>`);

  initTheme(document.getElementById('theme'));
}
