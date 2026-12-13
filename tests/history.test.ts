import { expect, test } from "bun:test";
import { mergeHistory, nearestTrend, trendTime } from "../src/history";
import type { Trend } from "../src/mygo";

const point = (time: number) => ({ at: new Date(time).toISOString(), cpu: null } as Trend);
test("incremental history preserves samples, gaps and retention without duplicates or future points", () => {
  const current = [point(0), point(2000), point(4000)];
  const next = [point(4000), point(6000), point(12000)];
  const result = mergeHistory(current, next, 6000, 4);
  expect(result.map(trendTime)).toEqual([2000, 4000, 6000]);
  expect(result[0]).toBe(current[1]);
  expect(result[2]?.cpu).toBeNull();
  expect(current).toHaveLength(3);
  expect(mergeHistory(result, [point(20000)], 20000, 4).map(trendTime)).toEqual([20000]);
});

test("inspection respects the displayed window, null samples, sleep gaps and exact times", () => {
  const samples = [point(0), point(2000), point(4000), point(40000), point(42000)];
  const nearest = (at: number) => nearestTrend(samples, at, 1100, 40900, 2);
  expect(nearest(1100)).toBe(samples[1]);
  expect(nearest(3001)).toBe(samples[2]);
  expect(nearest(4000)).toBe(samples[2]);
  expect(nearest(19000)).toBeUndefined();
  expect(nearest(40900)).toBe(samples[3]);
  expect(nearestTrend(samples, 1000, 600, 1200, 2)).toBeUndefined();
  expect(nearestTrend([], 0, 0, 1000, 2)).toBeUndefined();
});

test("mergeHistory binary-search path preserves exact retention window on large histories", () => {
  const large = Array.from({ length: 40 }, (_, i) => point(i * 2000));
  const merged = mergeHistory(large, [point(78000), point(80000), point(90000)], 80000, 10);
  expect(merged.map(trendTime)).toEqual([70000, 72000, 74000, 76000, 78000, 80000]);
  expect(merged[0]).toBe(large[35]);
});
