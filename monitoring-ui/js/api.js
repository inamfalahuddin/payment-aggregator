// api.js — pemanggil endpoint admin (/v1/admin) dan metrik (/metrics).
// Akses admin (CIDR internal + role ADMIN) diatur di sisi server/proxy, bukan di halaman ini.
export const API = '/v1/admin';

// GET /v1/admin{path}?{params}. Parameter kosong dilewati.
export async function api(path, params = {}) {
  const qs = new URLSearchParams(
    Object.entries(params).filter(([, v]) => v !== '' && v !== null && v !== undefined)
  );
  const query = qs.toString();
  const res = await fetch(`${API}${path}${query ? `?${query}` : ''}`, { headers: { Accept: 'application/json' } });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(body.error?.message || `HTTP ${res.status}`);
  return body;
}

export async function fetchText(url) {
  const res = await fetch(url);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.text();
}
