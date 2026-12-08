import { trendTime } from "./history";
import { t } from "./i18n";
import type { Trend } from "./mygo";
import { escapeHTML as e, percent, timeLabel } from "./format";

export type TrendKey = "cpu" | "memory" | "gpu" | "diskRead" | "diskWrite" | "download" | "upload" | "battery" | "power" | "cpuTemperature" | "gpuTemperature" | "ssdTemperature" | "batteryTemperature";

export interface LineChartOptions {
  axisLabels?: [string, string, string] | null;
  formatValue?: (value: number) => string;
  compact?: boolean;
}

export function bucketHistory(history: Trend[], keys: TrendKey[], end: number, seconds: number, count: number): (number[] | null)[] {
  const start = end - seconds * 1000;
  const buckets: { sums: number[]; count: number }[] = Array.from({ length: count }, () => ({ sums: keys.map(() => 0), count: 0 }));
  for (const point of history) {
    const at = trendTime(point);
    if (at < start || at > end) continue;
    const values = keys.map(key => point[key]);
    if (values.some(value => value == null)) continue;
    const bin = Math.min(count - 1, Math.floor((at - start) / (seconds * 1000) * count));
    for (let i = 0; i < keys.length; i++) buckets[bin]!.sums[i] = buckets[bin]!.sums[i]! + values[i]!;
    buckets[bin]!.count++;
  }
  return buckets.map(bucket => bucket.count ? bucket.sums.map(sum => sum / bucket.count) : null);
}

export function dots(history: Trend[], keys: TrendKey[], end: number, seconds: number, label: string, max = 100, geometry = { columns: 36, rows: 5, radius: 2.75 }): string {
  const { columns, rows, radius } = geometry;
  const data = bucketHistory(history, keys, end, seconds, columns);
  const ceiling = max || Math.max(1, ...data.map(values => values?.reduce((a, b) => a + b, 0) || 0));
  // One square cell per dot: the grid scales with its card instead of squeezing columns together.
  const pitch = radius * 3;
  const circles: string[] = [];
  for (let x = 0; x < columns; x++) {
    const values = data[x];
    const total = values?.reduce((a, b) => a + b, 0) || 0;
    for (let y = 0; y < rows; y++) {
      const level = (rows - y) / rows;
      const filled = values != null && total > 0 && level <= Math.max(1 / rows, total / ceiling);
      const secondary = filled && values!.length > 1 && level <= values![1]! / ceiling;
      circles.push(`<circle cx="${+((x + .5) * pitch).toFixed(2)}" cy="${+((y + .5) * pitch).toFixed(2)}" r="${radius}" class="${filled ? secondary ? "dot-secondary" : "dot-active" : values ? "dot-idle" : "dot-empty"}"/>`);
    }
  }
  return `<div class="dot-chart"><svg viewBox="0 0 ${+(columns * pitch).toFixed(2)} ${+(rows * pitch).toFixed(2)}" role="img" aria-label="${e(label)}${t("。淡色空白列表示该时段尚无样本。")}">${circles.join("")}</svg></div>`;
}

export function lineChart(history: Trend[], key: TrendKey, end: number, seconds: number, label: string, max = 100, secondary?: TrendKey, interval = 2, options?: LineChartOptions): string {
  const keys = secondary ? [key, secondary] : [key];
  const start = end - seconds * 1000;
  const data = history.filter(p => trendTime(p) >= start && trendTime(p) <= end);
  const ceiling = max || Math.max(1, ...data.flatMap(p => keys.map(k => p[k] || 0)));
  const formatVal = options?.formatValue || (max === 100 ? (v: number) => percent(v) : (v: number) => `${v.toFixed(1)}`);
  const compact = !!options?.compact;
  let areaPath = "";
  let lastX = -1;
  let lastY = -1;
  const scrubRows: string[] = [];

  const series = keys.map((seriesKey, i) => {
    let path = "", drawing = false, previous = 0;
    let segStartX = 0, segLastX = 0, segBody = "", segCount = 0;
    const flushArea = () => {
      if (i === 0 && segCount > 1) areaPath += `${segBody}L${segLastX.toFixed(1)},160 L${segStartX.toFixed(1)},160 Z `;
      segBody = ""; segCount = 0;
    };
    for (const point of data) {
      const value = point[seriesKey], at = trendTime(point);
      if (value == null) { flushArea(); drawing = false; continue; }
      if (at - previous > interval * 3000) { flushArea(); drawing = false; }
      const x = (at - start) / (seconds * 1000) * 900;
      const y = 160 - Math.min(1, Math.max(0, value) / ceiling) * 148;
      const cmd = `${drawing ? "L" : "M"}${x.toFixed(1)},${y.toFixed(1)} `;
      path += cmd;
      if (i === 0) {
        if (!drawing) segStartX = x;
        segBody += cmd;
        segLastX = x;
        segCount++;
        lastX = x;
        lastY = y;
        const secondaryValue = secondary ? point[secondary] : null;
        const formatted = secondaryValue != null ? `${formatVal(value)} / ${formatVal(secondaryValue)}` : formatVal(value);
        scrubRows.push(`${(x / 9).toFixed(2)},${(y / 1.7).toFixed(2)},${formatted.replace(/[|,]/g, " ")},${timeLabel(point.at)}`);
      }
      drawing = true;
      previous = at;
    }
    flushArea();
    return `<path d="${path}" class="${i ? "series-secondary" : "series-primary"}"/>`;
  }).join("");

  const hasData = data.filter(p => p[key] != null).length > 1;
  const axisLabels = compact || options?.axisLabels === null
    ? null
    : options?.axisLabels || (max === 100 ? ["100%", "50%", "0%"] : [formatVal(ceiling), formatVal(ceiling / 2), formatVal(0)]);
  const gradId = `chart-grad-${key}`;
  const endDot = hasData && lastX >= 0 && !compact
    ? `<span class="chart-end-dot" style="left:${(lastX / 9).toFixed(2)}%;top:${(lastY / 1.7).toFixed(2)}%" aria-hidden="true"></span>`
    : "";
  const scrubAttr = hasData && scrubRows.length ? ` data-scrub="${e(scrubRows.join("|"))}"` : "";
  const yAxisHtml = axisLabels ? `<div class="chart-y-axis" aria-hidden="true"><span>${e(axisLabels[0])}</span><span>${e(axisLabels[1])}</span><span>${e(axisLabels[2])}</span></div>` : "";
  return `<div class="line-chart${axisLabels ? " has-y-axis" : ""}${compact ? " is-compact" : ""}"${scrubAttr}><div class="chart-plot"><svg viewBox="0 0 900 170" preserveAspectRatio="none" role="img" aria-label="${e(label)}"><defs><linearGradient id="${gradId}" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color="currentColor" stop-opacity="0.18"/><stop offset="100%" stop-color="currentColor" stop-opacity="0"/></linearGradient></defs><path class="grid-line grid-dashed" d="M0 12H900M0 86H900"/><path class="grid-line" d="M0 160H900"/>${areaPath ? `<path d="${areaPath}" class="series-area" fill="url(#${gradId})"/>` : ""}${series}</svg>${endDot}<span class="chart-scrub-line" aria-hidden="true"></span><span class="chart-scrub-dot" aria-hidden="true"></span></div>${yAxisHtml}<div class="chart-tooltip" aria-hidden="true"></div>${!hasData ? `<span class="chart-empty">${t("等待两个有效样本")}</span>` : ""}</div><div class="chart-axis"><span>${seconds >= 3600 ? t("1 小时") : seconds / 60 + t(" 分钟")}${t("前")}</span><span>${t("现在")}</span></div>`;
}
