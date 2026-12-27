import { describe, expect, test } from "bun:test";
import { bucketHistory, dots, lineChart, overviewBuckets, renderDots, type TrendKey } from "../src/charts";
import { inspectionText } from "../src/chart-inspection";
import { temperatureColorThresholds } from "../rockshinops.json";
import type { Trend } from "../src/mygo";
const end = Date.parse("2026-10-26T12:00:00Z");
function point(secondsAgo: number, cpu: number | null): Trend {
  return { at: new Date(end - secondsAgo * 1000).toISOString(), cpu, memory: null, gpu: null, diskRead: null, diskWrite: null, download: null, upload: null, battery: null, power: null, cpuTemperature: null, gpuTemperature: null, ssdTemperature: null, batteryTemperature: null };
}
describe("real history rendering", () => {
  test("overview shares time bins while each card keeps its own complete samples", () => {
    const samples = [
      point(61, 99),
      { ...point(60, 0), gpu: 70, diskRead: 200, diskWrite: 0, download: 3 },
      { ...point(1, null), memory: 35, diskRead: 500, download: 0, upload: 12 },
      { ...point(0, 25), battery: 50, diskWrite: 40, download: 10, upload: 8 },
      point(-1, 100),
    ];
    const cards = overviewBuckets(samples, end, 60);
    const keys: Record<keyof typeof cards, TrendKey[]> = {
      cpu: ["cpu"], memory: ["memory"], gpu: ["gpu"], energy: ["battery"],
      disk: ["diskRead", "diskWrite"], network: ["download", "upload"],
    };
    for (const page of Object.keys(keys) as (keyof typeof cards)[]) {
      const max = keys[page].length === 2 ? 0 : 100;
      expect(renderDots(cards[page], page, max)).toBe(dots(samples, keys[page], end, 60, page, max));
    }
    expect(cards.cpu.counts[0]).toBe(1);
    expect(cards.cpu.sums[0]).toBe(0);
    expect(cards.disk.counts.at(-1)).toBe(0);
    expect(cards.network.counts.at(-1)).toBe(2);
  });
  test("compact process dots leave unrecorded time empty and use only measured samples", () => {
    const geometry = { columns: 42, rows: 6, radius: 1.7 };
    const count = (html: string, tone: string) => html.match(new RegExp(`class="dot-${tone}" d="([^"]+)"`))?.[1]?.match(/h0/g)?.length ?? 0;
    const empty = dots([], ["cpu"], end, 60, "CPU", 100, geometry);
    expect(count(empty, "empty")).toBe(252);
    expect(empty).not.toContain('class="dot-active"');
    const sampled = dots([point(0, 50)], ["cpu"], end, 60, "CPU", 100, geometry);
    expect(count(sampled, "active")).toBe(3);
    expect(count(sampled, "empty")).toBe(246);
  });
  test("process dots distinguish one core from three fully occupied cores", () => {
    const chart = dots([point(4, 100), point(0, 300)], ["cpu"], end, 60, "CPU", 100, { columns: 42, rows: 6, radius: 1.7 });
    expect(chart.match(/class="dot-active" d="([^"]+)"/)?.[1]?.match(/h0/g)).toHaveLength(8);
  });
  test("the minimum visible dot uses the upload color when there was no download", () => {
    const samples = [{ ...point(4, null), download: 100, upload: 0 }, { ...point(0, null), download: 0, upload: 1 }];
    const chart = dots(samples, ["download", "upload"], end, 60, "Network", 0);
    expect(chart.match(/class="dot-secondary" d="([^"]+)"/)?.[1]?.match(/h0/g)).toHaveLength(1);
  });
  test("does not fill unrecorded buckets or coerce unavailable readings into zero", () => {
    expect(bucketHistory([point(9, 0), point(8, 20), point(5, null), point(0, 80)], ["cpu"], end, 10, 5)).toEqual([[0], [20], null, null, [80]]);
  });
  test("excludes points outside the selected time range", () => {
    expect(bucketHistory([point(11, 90), point(-1, 90), point(0, 10)], ["cpu"], end, 10, 2)).toEqual([null, [10]]);
  });
  test("breaks paths across unavailable samples and sleep gaps", () => {
    const html = lineChart([point(30, 10), point(28, 20), point(26, null), point(24, 30), point(0, 40)], "cpu", end, 60, "CPU");
    const path = html.match(/<path d="([^"]*)" class="series-primary"/)![1]!;
    expect(path.match(/M/g)?.length).toBe(3);
    expect(path.match(/L/g)?.length).toBe(1);
  });
});


test("temperature charts break across invalid samples and sleep without inventing zero temperatures", () => {
 const samples = [55, 56, null, 57].map((v,i) => ({...point(10-i*2, null), cpuTemperature:v}));
 const html = lineChart(samples, "cpuTemperature", end, 60, "CPU °C", 125);
 const path = html.match(/<path d="([^"]*)" class="series-primary"/)![1]!;
 expect(path.match(/M/g)?.length).toBe(2);
 expect(path.match(/L/g)?.length).toBe(1);
 expect(path).not.toContain(",160.0");
});

test("lineChart renders separated area segments, y-axis ticks and scrub metadata only for valid spans", () => {
  const html = lineChart([point(30, 10), point(28, 20), point(26, null), point(4, 30), point(2, 40)], "cpu", end, 60, "CPU");
  const area = html.match(/<path d="([^"]*)" class="series-area"/)![1]!;
  expect(area.match(/Z/g)?.length).toBe(2);
  expect(html).toContain('class="chart-y-axis"');
  expect(html).toContain("100%");
  expect(html).toContain('class="chart-end-dot"');
  expect(html).toContain("data-scrub=");
  const compact = lineChart([{ ...point(4, null), cpuTemperature: 55 }, { ...point(2, null), cpuTemperature: 56 }], "cpuTemperature", end, 60, "CPU °C", 125, undefined, 2, { compact: true });
  expect(compact).not.toContain('class="chart-y-axis"');
  expect(compact).toContain("56.0 °C");
});

test("peak controls use independent maxima, prefer the latest tie and exclude samples outside the window", () => {
  const history = [
    { ...point(62, null), download: 5000, upload: 9000 },
    { ...point(20, null), download: 1200, upload: 0 },
    { ...point(16, null), download: 800, upload: 3100 },
    { ...point(2, null), download: 1200, upload: 400 },
  ];
  const html = lineChart(history, "download", end, 60, "Network", 0, "upload");
  expect(html).toContain(`data-peak="download" data-at="${end - 2000}"`);
  expect(html).toContain(`data-peak="upload" data-at="${end - 16000}"`);
  expect(html).toContain("1.2 KB/s");
  expect(html).toContain("3.1 KB/s");
  expect(html).toContain('data-scrub="download"');
  expect(html).not.toContain("800 B/s");
});

test("missing values never supply a peak, while measured zeros are inspectable", () => {
  const samples = [point(6, null), point(4, 0)];
  const sparse = lineChart(samples, "cpu", end, 60, "CPU");
  expect(sparse).not.toContain("data-peak=");
  expect(sparse).not.toContain("data-scrub=");
  const ready = lineChart([...samples, point(0, 0)], "cpu", end, 60, "CPU");
  expect(ready).toContain(`data-peak="cpu" data-at="${end}"`);
  expect(ready).toContain("0.0%");
});

test("inspection uses the same sample for usage and component temperature and keeps byte rates distinct", () => {
  const sample = { ...point(0, 42), gpu: 15, cpuTemperature: 68.5, gpuTemperature: 43, download: 2000, upload: 0 };
  expect(inspectionText(sample, "cpu")).toBe("42% · 68.5 °C");
  expect(inspectionText(sample, "gpu")).toBe("15% · 43.0 °C");
  expect(inspectionText({ ...sample, cpuTemperature: null }, "cpu")).toBe("42%");
  expect(inspectionText(sample, "download", "upload")).toMatch(/2.0 KB\/s .* 0 B\/s/);
  expect(inspectionText({ ...sample, upload: null }, "download", "upload")).toEndWith(" —");
});

test("a past temperature peak has its own color band even after cooling", () => {
  const samples = [temperatureColorThresholds.highCelsius, 25].map((v, i) => ({...point(2 - 2 * i, null), cpuTemperature: v}));
  const html = lineChart(samples, "cpuTemperature", end, 60, "CPU °C", 125, undefined, 2, { compact: true });
  expect(html).toMatch(/data-peak="cpuTemperature"[^>]+data-temperature-level="high"/);
});

test("the overview dot grid stays bounded even with all four tones present", () => {
  const samples = [{...point(30, null), download: 30, upload: 50}, {...point(0, null), download: 0, upload: 0}];
  const html = dots(samples, ["download", "upload"], end, 60, "Rates");
  expect(html.match(/<path /g)).toHaveLength(4);
  expect(html.match(/h0/g)).toHaveLength(180);
  expect(html).toContain('stroke-linecap="round" stroke-width="5.5"');
});

test("a missing current reading cannot leave a live marker on a historical point", () => {
  const history = [point(6, 30), point(4, 42)];
  const gap = lineChart([...history, point(0, null)], "cpu", end, 60, "CPU");
  expect(gap).not.toContain('class="chart-end-dot"');
  expect(gap).toContain('data-peak="cpu"');
  expect(lineChart(history, "cpu", end, 60, "CPU")).not.toContain('class="chart-end-dot"');
  expect(lineChart([point(0, 0)], "cpu", end, 60, "CPU")).toContain('class="chart-end-dot"');
});

test("dense 1-hour line charts decimate vertices while preserving peaks, troughs and breaks", () => {
  const samples = Array.from({ length: 1800 }, (_, i) => {
    const ago = (1799 - i) * 2;
    if (i === 900) return point(ago, null);
    if (i === 400) return point(ago, 98);
    if (i === 1200) return point(ago, 2);
    return point(ago, 40 + (i % 15));
  });
  const html = lineChart(samples, "cpu", end, 3600, "CPU");
  const path = html.match(/<path d="([^"]*)" class="series-primary"/)![1]!;
  expect(path.match(/M/g)?.length).toBe(2);
  const vertices = path.match(/[ML]/g)?.length ?? 0;
  expect(vertices).toBeLessThan(700);
  expect(html).toContain("98%");
  expect(path).toContain(`,${(160 - 0.98 * 148).toFixed(1)}`);
  expect(path).toContain(`,${(160 - 0.02 * 148).toFixed(1)}`);
});
