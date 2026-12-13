import type { Trend } from "./mygo";

// Samples are immutable; all charts share their parsed timestamps.
const timestamps = new WeakMap<Trend, number>();
export function trendTime(point: Trend): number {
  let time = timestamps.get(point);
  if (time === undefined) { time = Date.parse(point.at); timestamps.set(point, time); }
  return time;
}

export function historyRange(history: Trend[], start: number, end: number): [number, number] {
  const n = history.length;
  if (n === 0) return [0, 0];
  if (n <= 16) return [0, n];
  let lo = 0, hi = n;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (trendTime(history[mid]!) < start) lo = mid + 1;
    else hi = mid;
  }
  const first = lo;
  hi = n;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (trendTime(history[mid]!) <= end) lo = mid + 1;
    else hi = mid;
  }
  return [first, lo];
}

export function mergeHistory(current: Trend[], incoming: Trend[], end: number, seconds: number): Trend[] {
  const cutoff = end - seconds * 1000;
  let result: Trend[];
  if (current.length > 16) {
    const [lo, hi] = historyRange(current, cutoff, end);
    result = current.slice(lo, hi);
  } else {
    result = [];
    for (let i = 0; i < current.length; i++) {
      const point = current[i]!;
      const at = trendTime(point);
      if (at >= cutoff && at <= end) result.push(point);
    }
  }
  const last = result.length ? trendTime(result[result.length - 1]!) : -Infinity;
  for (let i = 0; i < incoming.length; i++) {
    const point = incoming[i]!;
    const at = trendTime(point);
    if (at > last && at >= cutoff && at <= end) result.push(point);
  }
  return result;
}

// The native monitor starts a new history generation when the clock moves back.
export function nearestTrend(history: Trend[], target: number, start: number, end: number, interval: number): Trend | undefined {
  let lo = 0, hi = history.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (trendTime(history[mid]!) < target) lo = mid + 1;
    else hi = mid;
  }
  const left = history[lo - 1], right = history[lo];
  const before = left && trendTime(left) >= start ? left : undefined;
  const after = right && trendTime(right) <= end ? right : undefined;
  const point = before && (!after || target - trendTime(before) < trendTime(after) - target) ? before : after;
  // Don't snap a pointer in a sleep gap or an unrecorded region to a distant reading.
  return point && Math.abs(trendTime(point) - target) <= interval * 1000 ? point : undefined;
}
