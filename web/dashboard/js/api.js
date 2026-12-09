// Client for the admin API (/v1/admin/*). The API checks the caller's IP and the
// X-Admin-Role header, so the role the operator enters is sent with each request.

const ROLE_KEY = 'pa-admin-role';

export function getAdminRole() {
  return localStorage.getItem(ROLE_KEY) ?? 'ADMIN';
}

export function setAdminRole(role) {
  localStorage.setItem(ROLE_KEY, role);
}

export class ApiError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}

async function call(method, path, body) {
  const headers = { 'X-Admin-Role': getAdminRole() };
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const res = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const text = await res.text();
      const parsed = JSON.parse(text);
      msg = parsed?.error?.message || msg;
    } catch {
      /* keep the status message */
    }
    throw new ApiError(res.status, msg);
  }
  if (res.status === 204) return null;
  if (!(res.headers.get('content-type') ?? '').includes('application/json')) {
    throw new ApiError(res.status, 'Respons bukan JSON dari API.');
  }
  return res.json();
}

export async function listChannels() {
  return (await call('GET', '/v1/admin/channels')).data;
}

export function saveChannel(code, channel) {
  return call('PUT', `/v1/admin/channels/${encodeURIComponent(code)}`, channel);
}

export function deleteChannel(code) {
  return call('DELETE', `/v1/admin/channels/${encodeURIComponent(code)}`);
}

export async function vendorHealth() {
  return (await call('GET', '/v1/admin/vendors/health')).data;
}

export function setCircuit(vendor, action) {
  return call('POST', `/v1/${encodeURIComponent(vendor.toLowerCase())}/circuit`, { action });
}

// GET helper for admin reads. Same role header and JSON check as call().
export function getJSON(path) {
  return call('GET', path);
}

// GET /v1/admin{path}?{params}. Parameter kosong atau null dilewati.
export function adminGet(path, params = {}) {
  const qs = new URLSearchParams(
    Object.entries(params).filter(([, v]) => v !== '' && v !== null && v !== undefined),
  ).toString();
  return getJSON(`/v1/admin${path}${qs ? `?${qs}` : ''}`);
}

// POST /v1/admin{path} untuk aksi operator (cancel, refund). Body boleh kosong.
export function adminPost(path, body) {
  return call('POST', `/v1/admin${path}`, body);
}
