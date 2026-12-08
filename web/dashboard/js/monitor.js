// Polls /metrics (same origin) and keeps a rolling window of derived points for the charts.
import { parseExposition } from './prometheus.js';
import { computePoint } from './derive.js';

const MAX_POINTS = 120; // 10 minutes at the default 5s interval

export function createMonitor({ url = '/metrics', intervalMs = 5000, onUpdate = () => {} } = {}) {
  const state = { points: [], latest: null, error: null, lastOk: null };
  let prev = null;
  let timer = null;

  async function poll() {
    try {
      const res = await fetch(url, { cache: 'no-store' });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const cur = { t: Date.now() / 1000, samples: parseExposition(await res.text()) };
      const point = computePoint(prev, cur);
      prev = cur;
      if (point) {
        state.latest = point;
        state.points = [...state.points, point].slice(-MAX_POINTS);
      }
      state.error = null;
      state.lastOk = cur.t;
    } catch (err) {
      state.error = err instanceof Error ? err.message : String(err);
    }
    onUpdate(state);
  }

  return {
    state,
    start() {
      if (timer) return;
      poll();
      timer = setInterval(poll, intervalMs);
    },
    stop() {
      clearInterval(timer);
      timer = null;
    },
  };
}
