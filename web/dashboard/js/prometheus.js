// Parser for the Prometheus text exposition format, plus helpers for the
// counters and histograms the API exports.

const LINE = /^([a-zA-Z_:][a-zA-Z0-9_:]*)(\{.*\})?\s+(\S+)(?:\s+\S+)?$/;

/** @returns {{name: string, labels: Record<string,string>, value: number}[]} */
export function parseExposition(text) {
  const out = [];
  for (const raw of text.split('\n')) {
    const line = raw.trim();
    if (!line || line.startsWith('#')) continue;
    const m = LINE.exec(line);
    if (!m) continue;
    out.push({
      name: m[1],
      labels: m[2] ? parseLabels(m[2]) : {},
      value: parseValue(m[3]),
    });
  }
  return out;
}

export function parseValue(s) {
  if (s === '+Inf' || s === 'Inf') return Infinity;
  if (s === '-Inf') return -Infinity;
  return Number(s);
}

// s is the full "{k="v",...}" block, braces included.
function parseLabels(s) {
  const labels = {};
  const end = s.length - 1;
  let i = 1;
  while (i < end) {
    const eq = s.indexOf('=', i);
    if (eq < 0) break;
    const key = s.slice(i, eq).trim();
    i = eq + 2; // skip ="
    let val = '';
    while (i < end && s[i] !== '"') {
      if (s[i] === '\\' && i + 1 < end) {
        const c = s[i + 1];
        val += c === 'n' ? '\n' : c;
        i += 2;
      } else {
        val += s[i++];
      }
    }
    i++; // closing quote
    labels[key] = val;
    if (s[i] === ',') i++;
    while (i < end && s[i] === ' ') i++;
  }
  return labels;
}

/** Sum of values for series of `name` whose labels satisfy pred (default: all). */
export function sumWhere(samples, name, pred = () => true) {
  let total = 0;
  for (const s of samples) if (s.name === name && pred(s.labels)) total += s.value;
  return total;
}

/** Sum grouped by one label: { [labelValue]: sum }. */
export function sumByLabel(samples, name, label, pred = () => true) {
  const out = {};
  for (const s of samples) {
    if (s.name !== name || !pred(s.labels) || !(label in s.labels)) continue;
    const key = s.labels[label];
    out[key] = (out[key] ?? 0) + s.value;
  }
  return out;
}

/**
 * Cumulative histogram buckets for `name`, summed across series.
 * @returns {{le: number, count: number}[]} sorted by le (Infinity last)
 */
export function histogramBuckets(samples, name, pred = () => true) {
  const byLe = new Map();
  for (const s of samples) {
    if (s.name !== `${name}_bucket` || !pred(s.labels) || s.labels.le === undefined) continue;
    const le = parseValue(s.labels.le);
    byLe.set(le, (byLe.get(le) ?? 0) + s.value);
  }
  return [...byLe.entries()].map(([le, count]) => ({ le, count })).sort((a, b) => a.le - b.le);
}

/**
 * Quantile from cumulative buckets, linearly interpolated inside the bucket
 * (the same method as Prometheus histogram_quantile). Returns NaN with no data.
 */
export function histogramQuantile(q, buckets) {
  if (!buckets.length) return NaN;
  const total = buckets[buckets.length - 1].count;
  if (!(total > 0)) return NaN;
  const rank = q * total;
  let prevLe = 0;
  let prevCount = 0;
  for (const b of buckets) {
    if (b.count >= rank) {
      if (b.le === Infinity) return prevLe;
      const span = b.count - prevCount;
      if (span <= 0) return b.le;
      return prevLe + ((b.le - prevLe) * (rank - prevCount)) / span;
    }
    prevLe = b.le;
    prevCount = b.count;
  }
  return prevLe;
}
