import { chartValue, chartY, seriesName, type TrendKey } from "./charts";
import { timeLabel } from "./format";
import { nearestTrend, trendTime } from "./history";
import type { Trend } from "./mygo";

export function inspectionText(point: Trend, primary: TrendKey, secondary?: TrendKey): string {
  if (secondary) {
    return [primary, secondary].map(key =>
      `${seriesName(key)} ${point[key] == null ? "—" : chartValue(key, point[key])}`
    ).join(" · ");
  }
  const temperature = primary === "cpu" ? point.cpuTemperature : primary === "gpu" ? point.gpuTemperature : null;
  const value = chartValue(primary, point[primary]!);
  return temperature == null ? value : `${value} · ${temperature.toFixed(1)} °C`;
}

export function bindChartInspection(root: HTMLElement, state: { history: Trend[] }) {
  let selected: HTMLButtonElement | null = null;
  let hover: { chart: HTMLElement; clientX: number } | null = null;
  let visible: HTMLElement | null = null;
  let cachedPlot: HTMLElement | null = null;
  let cachedRect: { width: number; left: number } | null = null;
  let lastRendered: { chart: HTMLElement; point: Trend; key: TrendKey; start: number; end: number; width: number } | null = null;
  let hoverFrame = 0;

  function clearCache() {
    cachedPlot = null;
    cachedRect = null;
    lastRendered = null;
  }

  function update(useCachedRect: boolean) {
    if (selected && !selected.isConnected) selected = null;
    if (hover && !hover.chart.isConnected) hover = null;
    const chart = selected
      ? selected.closest(".chart-axis")!.previousElementSibling as HTMLElement
      : hover?.chart;
    if (visible !== chart) {
      visible?.classList.remove("scrubbing");
      clearCache();
    }
    visible = chart ?? null;
    if (!chart?.dataset.scrub) { chart?.classList.remove("scrubbing"); lastRendered = null; return; }

    const plot = useCachedRect && cachedPlot && cachedPlot.parentElement === chart
      ? cachedPlot
      : chart.querySelector<HTMLElement>(".chart-plot")!;
    if (!useCachedRect || plot !== cachedPlot || !cachedRect) {
      const rect = plot.getBoundingClientRect();
      cachedPlot = plot;
      cachedRect = { width: rect.width, left: rect.left };
    }
    const { width, left } = cachedRect;
    const { interval, ceiling, secondary } = chart.dataset;
    const scrub = chart.dataset.scrub as TrendKey;
    const start = Number(chart.dataset.start), end = Number(chart.dataset.end);
    const span = end - start;
    const target = selected ? Number(selected.dataset.at) : start + (hover!.clientX - left) / width * span;
    const point = width && target >= start && target <= end
      ? nearestTrend(state.history, target, start, end, Number(interval)) : undefined;
    const key = (selected?.dataset.peak || scrub) as TrendKey;
    const value = point?.[key];
    if (!point || value == null) { chart.classList.remove("scrubbing"); lastRendered = null; return; }

    if (lastRendered && lastRendered.chart === chart && lastRendered.point === point && lastRendered.key === key && lastRendered.start === start && lastRendered.end === end && lastRendered.width === width) {
      return;
    }
    lastRendered = { chart, point, key, start, end, width };

    const x = (trendTime(point) - start) / span * width;
    const y = chartY(value, Number(ceiling)) / 1.7;
    chart.style.setProperty("--probe-x", `${x}px`);
    chart.style.setProperty("--probe-y", `${y}%`);
    chart.style.setProperty("--probe-right", `${width - x}px`);
    const tip = chart.querySelector<HTMLElement>(".chart-tooltip")!;
    tip.classList.toggle("below", y < 50);
    const label = inspectionText(point, scrub, secondary as TrendKey);
    const stamp = timeLabel(point.at);
    const existingText = tip.firstChild;
    const existingSpan = existingText?.nextSibling;
    if (existingText && existingText.nodeType === 3 && existingSpan instanceof HTMLSpanElement && !existingSpan.nextSibling) {
      if (existingText.nodeValue !== label) existingText.nodeValue = label;
      if (existingSpan.textContent !== stamp) existingSpan.textContent = stamp;
    } else {
      tip.replaceChildren(label, Object.assign(document.createElement("span"), { textContent: stamp }));
    }
    chart.dataset.highlight = key === secondary ? "secondary" : "primary";
    chart.classList.add("scrubbing");
    selected?.setAttribute("aria-pressed", "true");
  }

  function refresh() {
    clearCache();
    update(false);
  }

  function scheduleHoverUpdate() {
    if (hoverFrame) return;
    hoverFrame = requestAnimationFrame(() => {
      hoverFrame = 0;
      update(true);
    });
  }

  function select(button: HTMLButtonElement | null) {
    selected?.setAttribute("aria-pressed", "false");
    selected = button === selected ? null : button;
    hover = null;
    refresh();
  }

  root.addEventListener("click", event => {
    const button = (event.target as Element).closest<HTMLButtonElement>("[data-peak]");
    if (button || selected) select(button);
  });
  document.addEventListener("keydown", event => {
    if (event.key === "Escape" && selected) select(null);
  });
  root.addEventListener("pointermove", event => {
    if (selected) return;
    const chart = (event.target as Element).closest<HTMLElement>(".line-chart[data-scrub] .chart-plot")?.parentElement;
    if (!chart && !hover) return;
    hover = chart ? { chart, clientX: event.clientX } : null;
    scheduleHoverUpdate();
  });
  root.addEventListener("pointerleave", () => {
    if (hoverFrame) { cancelAnimationFrame(hoverFrame); hoverFrame = 0; }
    if (hover) { hover = null; refresh(); }
  });
  window.addEventListener("resize", refresh);
  return refresh;
}
