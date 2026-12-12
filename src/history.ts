import type { Trend } from "./mygo";

// Samples are immutable; all charts share their parsed timestamps.
const timestamps = new WeakMap<Trend, number>();
export function trendTime(point: Trend): number {
  let time = timestamps.get(point);
  if (time === undefined) { time = Date.parse(point.at); timestamps.set(point, time); }
  return time;
}

export function mergeHistory(current: Trend[], incoming: Trend[], end: number, seconds: number): Trend[] {
  const cutoff = end - seconds * 1000;
  const retained = current.filter(point => trendTime(point) >= cutoff && trendTime(point) <= end);
  const last = retained.length ? trendTime(retained[retained.length - 1]!) : -Infinity;
  return retained.concat(incoming.filter(point => trendTime(point) > last && trendTime(point) >= cutoff && trendTime(point) <= end));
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
