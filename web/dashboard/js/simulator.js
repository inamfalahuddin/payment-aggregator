// Simulator QRIS: helper untuk halaman dashboard yang berbicara langsung ke mock DOKU
// (cmd/mock-doku). Bukan bagian dari API aggregator. Mock hanya ada di development.

export const DEFAULT_MOCK_URL = 'http://127.0.0.1:8090';
const URL_KEY = 'pa-mock-doku-url';

// Alamat mock disimpan di browser, supaya operator tidak mengetiknya ulang.
export function getMockUrl() {
  return localStorage.getItem(URL_KEY) ?? DEFAULT_MOCK_URL;
}

export function setMockUrl(url) {
  localStorage.setItem(URL_KEY, normalizeBase(url));
}

// Menerima hanya origin http(s), dan membuang garis miring di akhir.
export function normalizeBase(raw) {
  const text = String(raw ?? '').trim();
  let url;
  try {
    url = new URL(text);
  } catch {
    throw new Error('URL mock harus diawali http:// atau https://');
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') {
    throw new Error('URL mock harus diawali http:// atau https://');
  }
  return text.replace(/\/+$/, '');
}

// Kode latestTransactionStatus dari DOKU mock (lihat internal/mock/doku/contract.go).
const STATUS = {
  '00': { label: 'SUCCESS', cls: 'good' },
  '03': { label: 'PENDING', cls: 'warning' },
  '04': { label: 'REFUNDED', cls: 'muted' },
  '05': { label: 'CANCELED', cls: 'muted' },
  '06': { label: 'FAILED', cls: 'critical' },
};

export function statusView(code) {
  return STATUS[code] ?? { label: String(code), cls: 'muted' };
}

// Hanya QR yang masih menunggu bayar yang bisa dibayar atau digagalkan.
export function canChange(code) {
  return code === '03';
}

export function qrUrl(base, partnerRef) {
  return `${base}/__mock/qris/${encodeURIComponent(partnerRef)}/qr.png`;
}

async function mockFetch(base, path, init = {}) {
  const res = await fetch(`${base}${path}`, { cache: 'no-store', ...init });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(body.error || `HTTP ${res.status}`);
  return body;
}

export function listQRIS(base) {
  return mockFetch(base, '/__mock/qris');
}

export function payQRIS(base, partnerRef) {
  return mockFetch(base, `/__mock/qris/${encodeURIComponent(partnerRef)}/pay`, { method: 'POST' });
}

export function failQRIS(base, partnerRef) {
  return mockFetch(base, `/__mock/qris/${encodeURIComponent(partnerRef)}/fail`, { method: 'POST' });
}
