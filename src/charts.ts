import { historyRange, trendTime } from "./history";
import { t } from "./i18n";
import type { Trend } from "./mygo";
import { escapeHTML as e, formatRate, percent, temperatureLevel, timeLabel } from "./format";

export type TrendKey = "cpu" | "memory" | "gpu" | "diskRead" | "diskWrite" | "download" | "upload" | "battery" | "power" | "cpuTemperature" | "gpuTemperature" | "ssdTemperature" | "batteryTemperature";

export interface LineChartOptions {
  axisLabels?: [string, string, string] | null;
  compact?: boolean;
}

const overviewGrid = { columns: 36, rows: 5, radius: 2.75 };

function chartWindow(history: Trend[], end: number, seconds: number) {
  const span = seconds * 1000;
  const start = end - span;
  const [lo, hi] = historyRange(history, start, end);
  return { lo, hi, start, span };
}

function buckets(keyCount = 1, columns = overviewGrid.columns) {
  return { sums: new Float64Array(columns * keyCount), counts: new Int32Array(columns), keyCount };
}

type DotBuckets = ReturnType<typeof buckets>;

function addSample({ sums, counts, keyCount }: DotBuckets, bin: number, first: number | null, second?: number | null) {
  if (first == null) return;
  const base = bin * keyCount;
  if (keyCount === 2) {
    if (second == null) return;
    sums[base + 1] = sums[base + 1]! + second;
  }
  sums[base] = sums[base]! + first;
  counts[bin] = counts[bin]! + 1;
}

// Overview cards share one time axis. Missing values only affect their own series.
export function overviewBuckets(history: Trend[], end: number, seconds: number) {
  const cpu = buckets(), memory = buckets(), gpu = buckets(), battery = buckets();
  const disk = buckets(2), network = buckets(2);
  const { lo, hi, start, span } = chartWindow(history, end, seconds);
  const { columns } = overviewGrid;
  for (let i = lo; i < hi; i++) {
    const p = history[i]!;
    const at = trendTime(p);
    if (at < start || at > end) continue;
    const bin = Math.min(columns - 1, Math.floor((at - start) / span * columns));
    addSample(cpu, bin, p.cpu);
    addSample(memory, bin, p.memory);
    addSample(gpu, bin, p.gpu);
    addSample(battery, bin, p.battery);
    addSample(disk, bin, p.diskRead, p.diskWrite);
    addSample(network, bin, p.download, p.upload);
  }
  return { cpu, memory, gpu, disk, network, energy: battery };
}

function bucketHistoryTyped(history: Trend[], keys: TrendKey[], end: number, seconds: number, columns: number) {
  const { lo, hi, start, span } = chartWindow(history, end, seconds);
  const result = buckets(keys.length, columns);
  const { sums, counts } = result;
  const first = keys[0]!, second = keys[1]!;
  for (let i = lo; i < hi; i++) {
    const point = history[i]!;
    const at = trendTime(point);
    if (at < start || at > end) continue;
    const bin = Math.min(columns - 1, Math.floor((at - start) / span * columns));
    if (keys.length === 1) addSample(result, bin, point[first]);
    else if (keys.length === 2) addSample(result, bin, point[first], point[second]);
    else {
      if (keys.some(key => point[key] == null)) continue;
      for (let k = 0; k < keys.length; k++) {
        const idx = bin * keys.length + k;
        sums[idx] = sums[idx]! + point[keys[k]!]!;
      }
      counts[bin] = counts[bin]! + 1;
    }
  }
  return result;
}

export function bucketHistory(history: Trend[], keys: TrendKey[], end: number, seconds: number, count: number): (number[] | null)[] {
  const keyCount = keys.length;
  const { sums, counts } = bucketHistoryTyped(history, keys, end, seconds, count);
  const result: (number[] | null)[] = new Array(count);
  for (let b = 0; b < count; b++) {
    const c = counts[b]!;
    if (!c) { result[b] = null; continue; }
    const base = b * keyCount;
    const avg = new Array<number>(keyCount);
    for (let k = 0; k < keyCount; k++) avg[k] = sums[base + k]! / c;
    result[b] = avg;
  }
  return result;
}

interface DotGridCache {
  viewBox: string;
  cells: string[];
  levels: number[];
}

const dotGridCache = new Map<string, DotGridCache>();

function getDotGrid(columns: number, rows: number, radius: number): DotGridCache {
  const cacheKey = `${columns}:${rows}:${radius}`;
  let grid = dotGridCache.get(cacheKey);
  if (!grid) {
    // One square cell per dot: the grid scales with its card instead of squeezing columns together.
    const pitch = radius * 3;
    const cells = new Array<string>(columns * rows);
    const levels = new Array<number>(rows);
    for (let y = 0; y < rows; y++) levels[y] = (rows - y) / rows;
    for (let x = 0; x < columns; x++) {
      const cx = +((x + .5) * pitch).toFixed(2);
      for (let y = 0; y < rows; y++) {
        cells[x * rows + y] = `M${cx} ${+((y + .5) * pitch).toFixed(2)}h0`;
      }
    }
    grid = { viewBox: `0 0 ${+(columns * pitch).toFixed(2)} ${+(rows * pitch).toFixed(2)}`, cells, levels };
    dotGridCache.set(cacheKey, grid);
  }
  return grid;
}

export function dots(history: Trend[], keys: TrendKey[], end: number, seconds: number, label: string, max = 100, geometry = overviewGrid): string {
  return renderDots(bucketHistoryTyped(history, keys, end, seconds, geometry.columns), label, max, geometry);
}

export function renderDots({ sums, counts, keyCount }: DotBuckets, label: string, max = 100, geometry = overviewGrid): string {
  const { rows, radius } = geometry;
  const columns = counts.length;
  const totals = new Float64Array(columns);
  // A process can use more than one full CPU core.
  let ceiling = Math.max(1, max);
  for (let x = 0; x < columns; x++) {
    const c = counts[x]!;
    if (!c) continue;
    const base = x * keyCount;
    let total = 0;
    for (let k = 0; k < keyCount; k++) total += sums[base + k]! / c;
    totals[x] = total;
    if (total > ceiling) ceiling = total;
  }
  const { viewBox, cells, levels } = getDotGrid(columns, rows, radius);
  const minLevel = 1 / rows;
  // Round caps turn zero-length segments into circles. Group by tone to patch
  // at most four paths per chart without rebuilding hundreds of SVG nodes.
  let active = "", secondary = "", idle = "", empty = "";
  const hasSecondary = keyCount > 1;
  for (let x = 0; x < columns; x++) {
    const c = counts[x]!;
    const total = totals[x]!;
    const cellBase = x * rows;
    if (!c) {
      for (let y = 0; y < rows; y++) empty += cells[cellBase + y]!;
      continue;
    }
    if (total <= 0) {
      for (let y = 0; y < rows; y++) idle += cells[cellBase + y]!;
      continue;
    }
    const threshold = Math.max(minLevel, total / ceiling);
    const valBase = x * keyCount;
    const primaryZero = hasSecondary && sums[valBase]! === 0;
    const secondaryThreshold = hasSecondary ? (sums[valBase + 1]! / c) / ceiling : -1;
    for (let y = 0; y < rows; y++) {
      const level = levels[y]!;
      if (level <= threshold) {
        if (hasSecondary && (primaryZero || level <= secondaryThreshold)) secondary += cells[cellBase + y]!;
        else active += cells[cellBase + y]!;
      } else {
        idle += cells[cellBase + y]!;
      }
    }
  }
  let segments = "";
  if (active) segments += `<path class="dot-active" d="${active}"/>`;
  if (secondary) segments += `<path class="dot-secondary" d="${secondary}"/>`;
  if (idle) segments += `<path class="dot-idle" d="${idle}"/>`;
  if (empty) segments += `<path class="dot-empty" d="${empty}"/>`;
  return `<div class="dot-chart"><svg stroke-linecap="round" stroke-width="${2 * radius}" fill="none" viewBox="${viewBox}" role="img" aria-label="${e(label)}${t("。淡色空白列表示该时段尚无样本。")}">${segments}</svg></div>`;
}

export function chartValue(key: TrendKey, value: number): string {
  if (key.endsWith("Temperature")) return `${value.toFixed(1)} °C`;
  if (key === "power") return `${value.toFixed(1)} W`;
  if (key === "diskRead" || key === "diskWrite" || key === "download" || key === "upload") return formatRate(value);
  return percent(value);
}

export function seriesName(key: TrendKey): string {
  switch (key) {
    case "diskRead": return t("读取");
    case "diskWrite": return t("写入");
    case "download": return t("下载");
    case "upload": return t("上传");
    default: return "";
  }
}

export function chartY(value: number, ceiling: number): number {
  return 160 - Math.min(1, Math.max(0, value) / ceiling) * 148;
}

function peakButton(key: TrendKey, peak: Trend, compact: boolean): string {
  const name = seriesName(key);
  const label = name ? t("{{name}}峰值", { name }) : t("峰值");
  const value = chartValue(key, peak[key]!);
  const level = key.endsWith("Temperature") ? ` data-temperature-level="${temperatureLevel(peak[key])}"` : "";
  const time = timeLabel(peak.at);
  const title = e(t("定位峰值，{{label}} {{value}}，{{time}}", { label, value, time }));
  return `<button type="button" class="chart-peak" data-peak="${key}" data-at="${trendTime(peak)}" aria-pressed="false" aria-label="${title}" title="${title}"${level}>${e(label)} <strong>${e(value)}</strong>${name || compact ? "" : ` <span>· ${e(time)}</span>`}</button>`;
}

export function lineChart(history: Trend[], key: TrendKey, end: number, seconds: number, label: string, max = 100, secondary?: TrendKey, interval = 2, options?: LineChartOptions): string {
  const keys = secondary ? [key, secondary] : [key];
  const start = end - seconds * 1000;
  const [lo, hi] = historyRange(history, start, end);
  let ceiling = max || 1;
  let lastDataPoint: Trend | undefined;
  let validCount = 0;
  if (max > 0 && history.length > 16) {
    validCount = hi - lo;
    lastDataPoint = hi > lo ? history[hi - 1] : undefined;
  } else {
    for (let p = lo; p < hi; p++) {
      const point = history[p]!;
      const at = trendTime(point);
      if (at < start || at > end) continue;
      validCount++;
      lastDataPoint = point;
      if (!max) {
        for (let k = 0; k < keys.length; k++) {
          const v = point[keys[k]!];
          if (v != null && v > ceiling) ceiling = v;
        }
      }
    }
  }
  const formatVal = (value: number) => chartValue(key, value);
  const compact = !!options?.compact;
  const span = seconds * 1000;
  const decimateThreshold = compact ? 160 : 360;
  const binWidth = compact ? 7.5 : 3;
  const shouldDecimate = validCount > decimateThreshold;
  let areaPath = "";
  let lastX = -1, lastY = -1;
  const peaks: string[] = [];

  const series = keys.map((seriesKey, i) => {
    const pathParts: string[] = [];
    const areaParts: string[] = [];
    let peak: Trend | undefined, count = 0;
    let previous = 0;
    // Reusable scratch buffer for one contiguous valid segment.
    const segX: number[] = [];
    const segY: number[] = [];

    const flushSegment = () => {
      const len = segX.length;
      if (len === 0) return;
      let body = "";
      if (!shouldDecimate || len <= 2) {
        body = `M${segX[0]!.toFixed(1)},${segY[0]!.toFixed(1)} `;
        for (let k = 1; k < len; k++) body += `L${segX[k]!.toFixed(1)},${segY[k]!.toFixed(1)} `;
      } else {
        // Lossless pixel-column min/max envelope: preserves exact start, end, and every peak/trough.
        const out: string[] = [`M${segX[0]!.toFixed(1)},${segY[0]!.toFixed(1)} `];
        let bucket = Math.floor(segX[0]! / binWidth);
        let minIdx = -1, maxIdx = -1;
        const emitBucket = () => {
          if (minIdx < 0) return;
          if (minIdx === maxIdx) {
            out.push(`L${segX[minIdx]!.toFixed(1)},${segY[minIdx]!.toFixed(1)} `);
          } else if (minIdx < maxIdx) {
            out.push(`L${segX[minIdx]!.toFixed(1)},${segY[minIdx]!.toFixed(1)} L${segX[maxIdx]!.toFixed(1)},${segY[maxIdx]!.toFixed(1)} `);
          } else {
            out.push(`L${segX[maxIdx]!.toFixed(1)},${segY[maxIdx]!.toFixed(1)} L${segX[minIdx]!.toFixed(1)},${segY[minIdx]!.toFixed(1)} `);
          }
          minIdx = -1;
          maxIdx = -1;
        };
        for (let k = 1; k < len - 1; k++) {
          const b = Math.floor(segX[k]! / binWidth);
          if (b !== bucket) {
            emitBucket();
            bucket = b;
          }
          const y = segY[k]!;
          if (minIdx < 0 || y < segY[minIdx]!) minIdx = k;
          if (maxIdx < 0 || y > segY[maxIdx]!) maxIdx = k;
        }
        emitBucket();
        out.push(`L${segX[len - 1]!.toFixed(1)},${segY[len - 1]!.toFixed(1)} `);
        body = out.join("");
      }
      pathParts.push(body);
      if (i === 0 && len > 1) {
        areaParts.push(`${body}L${segX[len - 1]!.toFixed(1)},160 L${segX[0]!.toFixed(1)},160 Z `);
      }
      segX.length = 0;
      segY.length = 0;
    };

    for (let p = lo; p < hi; p++) {
      const point = history[p]!;
      const at = trendTime(point);
      if (at < start || at > end) continue;
      const value = point[seriesKey];
      if (value == null) { flushSegment(); continue; }
      if (segX.length > 0 && at - previous > interval * 3000) flushSegment();
      const x = (at - start) / span * 900;
      const y = chartY(value, ceiling);
      count++;
      if (!peak || value >= peak[seriesKey]!) peak = point;
      segX.push(x);
      segY.push(y);
      if (i === 0 && point === lastDataPoint && end - at <= interval * 1000) {
        lastX = x;
        lastY = y;
      }
      previous = at;
    }
    flushSegment();
    if (i === 0 && areaParts.length) areaPath = areaParts.join("");
    if (peak && count > 1) peaks.push(peakButton(seriesKey, peak, compact));
    return `<path d="${pathParts.join("")}" class="${i ? "series-secondary" : "series-primary"}"/>`;
  }).join("");

  const hasData = peaks.length > 0;
  const axisLabels = compact || options?.axisLabels === null
    ? null
    : options?.axisLabels || (max === 100 ? ["100%", "50%", "0%"] : [formatVal(ceiling), formatVal(ceiling / 2), formatVal(0)]);
  const gradId = `chart-grad-${key}`;
  const endDot = lastY >= 0 && !compact
    ? `<span class="chart-end-dot" style="left:${(lastX / 9).toFixed(2)}%;top:${(lastY / 1.7).toFixed(2)}%" aria-hidden="true"></span>`
    : "";
  const scrubAttr = hasData ? ` data-scrub="${key}" data-secondary="${secondary ?? ""}" data-start="${start}" data-end="${end}" data-interval="${interval}" data-ceiling="${ceiling}"` : "";
  const peakControls = hasData ? `<div class="chart-peaks${secondary ? " dual" : ""}">${peaks.join("")}</div>` : "";
  const yAxisHtml = axisLabels ? `<div class="chart-y-axis" aria-hidden="true"><span>${e(axisLabels[0])}</span><span>${e(axisLabels[1])}</span><span>${e(axisLabels[2])}</span></div>` : "";
  return `<div class="line-chart${axisLabels ? " has-y-axis" : ""}${compact ? " is-compact" : ""}"${scrubAttr}><div class="chart-plot"><svg viewBox="0 0 900 170" preserveAspectRatio="none" role="img" aria-label="${e(label)}"><defs><linearGradient id="${gradId}" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color="currentColor" stop-opacity="0.18"/><stop offset="100%" stop-color="currentColor" stop-opacity="0"/></linearGradient></defs><path class="grid-line grid-dashed" d="M0 12H900M0 86H900"/><path class="grid-line" d="M0 160H900"/>${areaPath ? `<path d="${areaPath}" class="series-area" fill="url(#${gradId})"/>` : ""}${series}</svg>${endDot}<span class="chart-scrub-line" aria-hidden="true"></span><span class="chart-scrub-dot" aria-hidden="true"></span></div>${yAxisHtml}<div class="chart-tooltip" aria-hidden="true"></div>${!hasData ? `<span class="chart-empty">${t("等待两个有效样本")}</span>` : ""}</div><div class="chart-axis"><span>${seconds >= 3600 ? t("1 小时") : seconds / 60 + t(" 分钟")}${t("前")}</span>${peakControls}<span>${t("现在")}</span></div>`;
}
