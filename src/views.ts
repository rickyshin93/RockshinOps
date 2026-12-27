import { chargeManagement, type BatteryCareState } from "./battery-care";
import { appUninstallStatus, installedAppsView } from "./app-uninstall";
import { portsView } from "./ports-view";
import { devicesView, type DevicesViewState } from "./devices-view";
import { sensorsView } from "./sensors-view";
import { clipboardControls, clipboardFilters, clipboardView, type ClipboardViewState } from "./clipboard-view";
import { listeningPorts, filterPorts, type PortScope } from "./ports";
import { windowRows, type TableWindow } from "./table-window";
import { historyRange, trendTime } from "./history";
import { t, i18n } from "./i18n";
import type { AppInfo, Snapshot, Trend, ProcessList, Connections, AppUsage, Process } from "./mygo";
import { capacityParts, duration, escapeHTML as e, formatBytes, formatCapacity, formatMemory, formatRate, memoryParts, percent, rateParts, timeLabel } from "./format";
import { dots, lineChart, overviewBuckets, renderDots, type TrendKey } from "./charts";
import { appIcon, icon, processAppIcon } from "./icons";
import { sortControl } from "./dropdown";
import type { PreferencesState } from "./preferences-store";
import { connectionRows, connectionStatus, splitEndpoint, type ConnectionSort, type ConnectionSortKey } from "./connections";

export const pages = [
  { id: "overview", title: "概览", group: "" },
  { id: "processes", title: "进程", group: "" },
  { id: "connections", title: "连接", group: "" },
  { id: "devices", title: "设备连接", group: "" },
  { id: "cpu", title: "CPU", group: "硬件" },
  { id: "memory", title: "内存", group: "硬件" },
  { id: "gpu", title: "GPU", group: "硬件" },
  { id: "disk", title: "磁盘", group: "硬件" },
  { id: "network", title: "网络", group: "硬件" },
  { id: "energy", title: "能耗", group: "硬件" },
  { id: "sensors", title: "传感器", group: "硬件" },
  { id: "apps", title: "App", group: "系统" },
  { id: "cleanup", title: "清理", group: "系统" },
  { id: "menubar", title: "菜单栏管理", group: "系统" },
  { id: "launcher", title: "启动器", group: "系统" },
  { id: "clipboard", title: "剪贴板", group: "系统" },
  { id: "calculator", title: "计算器", group: "系统" },
  { id: "about", title: "关于本机", group: "系统" },
  { id: "settings", title: "设置", group: "系统" },
] as const;
export type Page = (typeof pages)[number]["id"];
export const metricPages: Page[] = ["overview", "cpu", "memory", "gpu", "disk", "network", "energy", "sensors"];
const hardwarePages: Page[] = ["cpu", "memory", "gpu", "disk", "network", "energy", "sensors"];

export function hasBatteryPowerReading(battery?: Snapshot["battery"] | null): boolean {
  return !!battery?.present && !battery.error && battery.watts != null;
}

export function settingsBatteryAvailabilityChanged(
  prev?: Snapshot["battery"] | null,
  next?: Snapshot["battery"] | null,
): boolean {
  return !!prev?.present !== !!next?.present || hasBatteryPowerReading(prev) !== hasBatteryPowerReading(next);
}

export interface ViewState extends BatteryCareState, DevicesViewState, ClipboardViewState {
  page: Page;
  prefs?: PreferencesState;
  tableWindow?: TableWindow;
  info: AppInfo | null;
  snapshot: Snapshot | null;
  history: Trend[];
  range: number;
  paused: boolean;
  processes: ProcessList | null;
  connections: Connections | null;
  connectionSort: ConnectionSort | null;
  connectionMode?: "all" | "ports";
  portScope?: PortScope;
  favoritePorts?: number[];
  portsLoaded?: boolean;
  portsSaving?: boolean;
  portsError?: string;
  portMessage?: { text: string; error: boolean };
  portAction?: { key: string; busy: boolean };
  selectedProcess: Pick<Process, "pid" | "identity"> | null;
  processTarget?: Pick<Process, "pid" | "identity"> | Pick<Process, "app">;
  processHistory?: Trend[];
  processAction?: { pid: number; identity: string; busy: boolean; error: boolean; message: string };
  processScope?: "all" | "apps" | "mine" | "system";
  processOrder?: { key: "name" | "cpu" | "memory" | "threads" | "pid" | "userId"; descending: boolean };
  query: string;
  sort: string;
  onlyMine: boolean;
  busy: boolean;
  processError: string;
  connectionError: string;
}

function isMac(state: ViewState): boolean { return state.info?.machine.platform === "darwin"; }
function unavailable(message = t("暂不可用")): string { return `<span class="unavailable">${e(message)}</span>`; }
function stat(label: string, value: string): string { return `<div><dt>${e(label)}</dt><dd>${value}</dd></div>`; }
function stats(items: [string, string][]): string { return `<dl class="stats-row">${items.map(([k, v]) => stat(k, v)).join("")}</dl>`; }
function badge(label: string, kind = ""): string { return `<span class="badge ${kind}">${e(label)}</span>`; }
function empty(title: string, detail: string, action = ""): string { return `<div class="empty-state"><h2>${e(title)}</h2><p>${e(detail)}</p>${action}</div>`; }
function note(text: string): string { return `<p class="source-note">${e(text)}</p>`; }
function notice(text: string): string { return `<div class="notice">${e(text)}</div>`; }
function value(parts: { value: string; unit: string } | null, label = t("采样中")): string { return parts ? `<span>${e(parts.value)}</span><small data-unit="${e(parts.unit)}">${e(parts.unit)}</small>` : `<span class="waiting-value">${e(label)}</span>`; }
function metricValue(number: number | null, unit: string, digits = 0, missing = t("不可用")): string {
  return value(number == null ? null : { value: number.toFixed(digits), unit }, missing);
}
function cpuValue(cpu: Snapshot["cpu"]): string {
  return metricValue(cpu.ready ? cpu.usage : null, "%", 0, cpu.error ? t("不可用") : t("采样中"));
}
function batteryTime(state: ViewState): string {
  const b = state.snapshot!.battery;
  if (b.charging && state.info?.machine.platform === "windows") return "—";
  if (!b.present || b.error || (b.externalPower && !b.charging)) return "—";
  if (b.minutes === 0) return t("不到 1 分钟");
  return b.minutes > 0 ? duration(b.minutes * 60) : t("估算中");
}
function chart(state: ViewState, key: TrendKey, title: string, max = 100, secondary?: TrendKey): string {
  return lineChart(state.history, key, Date.parse(state.snapshot!.updatedAt), state.range, title, max, secondary, state.info?.refreshSeconds || 2);
}

export function navigation(showClipboard = false): string {
  let previous = "";
  return pages.map(page => {
    if (page.id === "clipboard" && !showClipboard) return "";
    const heading = page.group && page.group !== previous ? `<p class="nav-group">${t(page.group)}</p>` : "";
    previous = page.group;
    return `${heading}<button type="button" class="nav-item" data-page="${page.id}" ${page.id === "overview" ? 'aria-current="page"' : ""}><span class="nav-icon">${icon(page.id === "energy" ? "battery" : page.id)}</span><span>${t(page.title)}</span><small id="nav-${page.id}"></small></button>`;
  }).join("");
}

export function actionControls(state: ViewState): string {
  if (state.page === "clipboard") return clipboardControls(state);
  if (state.page === "menubar" || state.page === "cleanup" || state.page === "launcher" || state.page === "calculator") return "";
  if (state.page === "settings") return `<span class="settings-shortcut">${isMac(state) ? "⌘," : "Ctrl+,"}</span>`;
  const ranges = [[60, t("1 分钟")], [300, t("5 分钟")], [900, t("15 分钟")], [3600, t("1 小时")]] as const;
  const history = metricPages.includes(state.page) ? `<div class="segmented" role="group" aria-label="${t("历史时间范围")}">${ranges.map(([seconds, label]) => `<button data-range="${seconds}" class="${state.range === seconds ? "selected" : ""}" aria-pressed="${state.range === seconds}">${label}</button>`).join("")}</div>` : "";
  const pause = metricPages.includes(state.page) || ["processes", "connections"].includes(state.page) ? `<button class="icon-button pause-button ${state.paused ? "selected" : ""}" data-action="pause" aria-pressed="${state.paused}" aria-label="${state.paused ? t("恢复实时视图") : t("暂停实时视图")}" title="${state.paused ? t("恢复实时视图") : t("暂停视图，菜单栏继续采集")}">${icon(state.paused ? "play" : "pause")}</button>` : "";
  if (["processes", "connections"].includes(state.page) && !(state.page === "connections" && state.connectionMode === "ports")) return pause;
  const refresh = `<button class="icon-button" data-action="refresh" ${state.busy ? 'aria-disabled="true" aria-busy="true"' : ""} aria-label="${t("立即刷新")}" title="${t("立即刷新")}">${icon("refresh")}</button>`;
  if (hardwarePages.includes(state.page)) return `${history}<div class="hw-tool-group">${pause}${refresh}</div>`;
  return `${history}${pause}${refresh}`;
}

export function filterControls(state: ViewState): string {
  if (state.page === "clipboard") return clipboardFilters(state, state.query);
  if (!["processes", "connections", "apps"].includes(state.page) || (state.page === "apps" && appUninstallStatus().reviewing)) return "";
  const sorting = ["processes", "connections"].includes(state.page) || (state.page === "apps" && appUninstallStatus().installed) ? "" : sortControl(state.sort, state.page === "processes");
  const modes = state.page === "connections" ? `<div class="segmented connection-modes" role="group" aria-label="${t("连接视图")}"><button data-connection-mode="all" aria-pressed="${state.connectionMode !== "ports"}" class="${state.connectionMode !== "ports" ? "selected" : ""}">${t("全部连接")}</button><button data-connection-mode="ports" aria-pressed="${state.connectionMode === "ports"}" class="${state.connectionMode === "ports" ? "selected" : ""}">${t("开发端口")}</button></div>` : "";
  return `${modes}<label class="search-field">${icon("search")}<input id="search" type="search" placeholder="${state.page === "connections" && state.connectionMode === "ports" ? t("搜索端口、进程或 PID") : ["processes", "connections"].includes(state.page) ? t("搜索") : state.page === "apps" && appUninstallStatus().installed ? t("搜索 App 名称或路径") : t("搜索名称或 PID")}" aria-label="${t("搜索")}${t(pages.find(p => p.id === state.page)!.title)}" value="${e(state.query)}" autocomplete="off" spellcheck="false"/></label>${sorting}${state.page === "processes" ? `<div class="segmented process-scopes" role="group" aria-label="${t("进程范围")}">${([["all", "全部"], ["apps", "App"], ["mine", "我的进程"], ["system", "系统"]] as const).map(([key, label]) => `<button data-process-scope="${key}" aria-pressed="${(state.processScope || "all") === key}" class="${(state.processScope || "all") === key ? "selected" : ""}">${t(label)}</button>`).join("")}</div>` : ""}`;
}

export function hasNetworkCounters(network: Snapshot["network"]): boolean {
  return !network.error && network.interfaces.some(item => item.included);
}

function overview(state: ViewState): string {
  const s = state.snapshot!, m = s.memory, b = s.battery;
  const end = Date.parse(s.updatedAt);
  const memoryOK = !m.error && m.total > 0;
  const batteryOK = b.present && !b.error;
  const networkOK = hasNetworkCounters(s.network);
  const capacityOK = !s.disk.capacityError && s.disk.volume.total > 0;
  const diskWaiting = s.disk.error ? t("不可用") : t("采样中");
  const batteryState = b.error ? t("电池不可用") : !b.present ? t("未检测到电池") : b.charging ? t("正在充电") : b.externalPower ? t("已连接电源") : t("使用电池");
  const gpuStats = trendStats(state, "gpu", end);
  const series = overviewBuckets(state.history, end, state.range);
  function card(page: keyof typeof series, color: string, title: string, label: string, main: string, items: [string, string][], max = 100, status = ""): string {
    return `<button class="metric-card ${color}" data-page="${page}" type="button"><div class="card-heading"><span class="card-icon content-icon">${icon(page === "energy" ? "battery" : page)}</span><h2>${e(title)}</h2><span class="card-chevron">${icon("chevron")}</span></div><p class="metric-label">${e(label)}</p><div class="metric-value">${main}${status}</div>${stats(items)}${renderDots(series[page], title + t("历史"), max)}</button>`;
  }
  const cards = [
    card("cpu", "cpu", "CPU", s.cpu.error || t("当前"), cpuValue(s.cpu), [[t("用户"), s.cpu.ready ? percent(s.cpu.user) : "—"], [t("系统"), s.cpu.ready ? percent(s.cpu.system) : "—"], [t("逻辑核心"), String(state.info?.machine.logicalCPUs || "—")]]),
    card("memory", "memory", t("内存"), memoryOK ? `${t("已使用，共")} ${formatMemory(m.total)}` : m.error, value(memoryOK ? memoryParts(m.used) : null, t("不可用")), isMac(state) ? [[t("App 内存"), memoryOK ? formatMemory(m.app) : "—"], [t("联动内存"), memoryOK ? formatMemory(m.wired) : "—"], [t("已压缩"), memoryOK ? formatMemory(m.compressed) : "—"]] : [[t("可用"), memoryOK ? formatMemory(m.available) : "—"], [t("已使用交换空间"), m.swapError ? "—" : formatMemory(m.swapUsed)], [t("交换空间总量"), m.swapError ? "—" : formatMemory(m.swapTotal)]], 100, memoryOK && m.pressure !== "unavailable" ? badge(t(m.pressure), m.pressure === "elevated" || m.pressure === "critical" ? "warning" : "") : ""),
    card("gpu", "gpu", "GPU", s.gpu.name || t("GPU 性能"), metricValue(s.gpu.available ? s.gpu.usage : null, "%"), [[t("内存"), s.gpu.available ? formatMemory(s.gpu.memory) : "—"], [t("范围平均"), gpuStats.average], [t("范围峰值"), gpuStats.peak]]),
    card("disk", "disk", t("磁盘"), capacityOK ? `${t("可用，共")} ${formatCapacity(s.disk.volume.total)}` : s.disk.capacityError || t("不可用"), value(capacityOK ? capacityParts(s.disk.volume.available) : null, t("不可用")), [[t("读取速度"), s.disk.ready ? formatRate(s.disk.readRate) : diskWaiting], [t("写入速度"), s.disk.ready ? formatRate(s.disk.writeRate) : diskWaiting], [t("驱动累计写入"), s.disk.error ? "—" : formatBytes(s.disk.writeBytes)]], 0),
    card("network", "network", t("网络"), t("下载速度 · 物理网络接口"), value(s.network.ready ? rateParts(s.network.download) : null, networkOK ? t("采样中") : t("不可用")), [[t("上传速度"), s.network.ready ? formatRate(s.network.upload) : networkOK ? t("采样中") : t("不可用")], [t("已接收"), networkOK ? formatBytes(s.network.received) : "—"], [t("已发送"), networkOK ? formatBytes(s.network.sent) : "—"]], 0),
    card("energy", "memory", t("电池"), batteryState, metricValue(batteryOK ? b.percent : null, "%"), [[b.charging ? t("充满还需") : t("预计剩余"), batteryTime(state)], [t("系统负载"), b.systemWatts != null ? `${b.systemWatts.toFixed(1)} W` : "—"], [t("健康度"), b.health != null ? percent(b.health) : "—"]]),
  ];
  return `<div class="overview-grid">${cards.join("")}${memoryComposition(state)}${appSummary(state, s.topMemory)}${cpuSummary(state, s.topCPU)}</div>`;
}

function trendStats(state: ViewState, key: TrendKey, end = Date.parse(state.snapshot!.updatedAt)): { average: string; peak: string } {
  const cutoff = end - state.range * 1000;
  const [lo, hi] = historyRange(state.history, cutoff, end);
  let sum = 0, max = -Infinity, count = 0;
  for (let i = lo; i < hi; i++) {
    const p = state.history[i]!;
    if (trendTime(p) < cutoff) continue;
    const v = p[key];
    if (v == null) continue;
    sum += v;
    if (v > max) max = v;
    count++;
  }
  return count ? { average: percent(sum / count), peak: percent(max) } : { average: "—", peak: "—" };
}

function memoryComposition(state: ViewState): string {
  const m = state.snapshot!.memory;
  const items: [string, number, string][] = isMac(state) ? [[t("App 内存"), m.app, "1"], [t("联动内存"), m.wired, "2"], [t("已压缩"), m.compressed, "3"], [t("可用"), m.available, "0"]] : [[t("已使用"), m.used, "1"], [t("可用"), m.available, "0"]];
  const segments: string[] = [];
  let offset = 0;
  for (const [, bytes, color] of items) {
    const portion = m.total ? bytes / m.total * 100 : 0;
    segments.push(`<circle class="ring-${color}" cx="60" cy="60" r="48" pathLength="100" stroke-dasharray="${portion} ${100 - portion}" stroke-dashoffset="${-offset}"/>`);
    offset += portion;
  }
  return `<section class="summary-card memory"><h2><span class="content-icon">${icon("memory")}</span>${t("内存构成")}</h2>${m.error || !m.total ? unavailable(m.error || t("不可用")) : `<div class="memory-composition"><div class="memory-ring"><svg viewBox="0 0 120 120" aria-hidden="true">${segments.join("")}</svg><div><strong>${percent(m.used / m.total * 100)}</strong><span>${t("已使用")}</span></div></div><dl class="ring-legend">${items.map(([name, bytes, color]) => `<div><dt><i class="legend-dot ring-${color}"></i>${name}</dt><dd>${formatMemory(bytes)}</dd></div>`).join("")}</dl></div>`}${note(t("可用空间包含可回收部分；缓存单独列于内存详情。"))}</section>`;
}

function appSummary(state: ViewState, apps: AppUsage[]): string {
  const max = Math.max(1, ...apps.map(app => app.memory));
  return `<section class="summary-card memory"><h2><span class="content-icon">${icon("apps")}</span>${t("App 内存占用")}</h2><div class="rank-list">${apps.slice(0, 5).map(app => `<button class="rank-item" data-app="${e(app.path)}">${appIcon(app.path, isMac(state))}<span class="rank-copy"><span class="rank-heading"><strong>${e(app.name)}</strong><span>${formatMemory(app.memory)}</span></span><span class="rank-track"><i style="transform:scaleX(${app.memory / max})"></i></span></span></button>`).join("") || unavailable(state.snapshot?.processError ? t("无法读取进程") : t("等待进程采样"))}</div>${note((isMac(state) ? t("按 App 包归并进程的物理内存占用。") : t("按可执行文件路径归并进程的常驻内存占用。")))}</section>`;
}

function cpuSummary(state: ViewState, processes: Process[]): string {
  const max = Math.max(1, ...processes.map(p => p.cpu));
  return `<section class="summary-card cpu"><h2><span class="content-icon">${icon("cpu")}</span>${t("CPU 活跃进程")}</h2><div class="rank-list">${processes.slice(0, 5).map(p => `<button class="rank-item" data-process="${p.pid}" data-identity="${e(p.identity)}"><span class="app-letter">${e(p.name.slice(0, 1).toUpperCase())}</span><span class="rank-copy"><span class="rank-heading"><strong>${e(p.name)}</strong><span>${p.cpuReady ? percent(p.cpu) : t("采样中")}</span></span><span class="rank-track"><i style="transform:scaleX(${p.cpu / max})"></i></span></span></button>`).join("") || unavailable(state.snapshot?.processError ? t("无法读取进程") : t("等待进程采样"))}</div>${note(t("单核占满为 100%；这不是 App 功耗排名。"))}</section>`;
}

function hwInfo(text: string): string {
  return `<span class="hw-info"><button type="button" class="hw-info-trigger" aria-label="${t("说明")}">${icon("info")}</button><span class="hw-info-popover" role="tooltip">${e(text)}</span></span>`;
}
function hwPanel(title: string, iconName: string, content: string, color = "neutral", opts: { extra?: string; info?: string; meta?: string } = {}): string {
  return `<section class="detail-card hw-card ${color}${opts.extra ? ` ${opts.extra}` : ""}"><div class="hw-card-head"><div class="hw-card-title"><span class="hw-line-icon">${icon(iconName)}</span><h2>${e(title)}</h2></div>${opts.meta ? `<span class="hw-card-meta">${e(opts.meta)}</span>` : ""}${opts.info ? hwInfo(opts.info) : ""}</div>${content}</section>`;
}
function hwBreakdown(items: { label: string; value: string; dot?: "primary" | "secondary" | "tertiary" | "muted" }[]): string {
  return `<div class="hw-breakdown">${items.map(item => `<div class="hw-brk-item"><span class="hw-brk-label">${item.dot ? `<i class="hw-brk-dot is-${item.dot}" aria-hidden="true"></i>` : ""}${e(item.label)}</span><span class="hw-brk-val">${item.value}</span></div>`).join("")}</div>`;
}
function hwStackedBar(segments: { pct: number; tone: "primary" | "secondary" | "tertiary" }[]): string {
  return `<div class="hw-stacked-bar" aria-hidden="true">${segments.map(s => `<span class="is-${s.tone}" style="width:${Math.max(0, Math.min(100, s.pct)).toFixed(1)}%"></span>`).join("")}</div>`;
}
function chipBadge(name: string, fallback: string): string {
  const apple = name.match(/\bM\d+\b/i);
  if (apple) return apple[0]!.toUpperCase();
  if (/intel/i.test(name)) return "x86";
  if (/amd|ryzen/i.test(name)) return "AMD";
  if (/nvidia|geforce|rtx/i.test(name)) return "NV";
  return fallback;
}
function hwFooter(left: string, right = ""): string {
  return `<footer class="hw-footer"><span>${e(left)}</span>${right ? `<span>${e(right)}</span>` : ""}</footer>`;
}
function hwCpuSummary(state: ViewState, processes: Process[]): string {
  const max = Math.max(1, ...processes.map(p => p.cpu));
  const native = isMac(state);
  const rows = processes.slice(0, 5).map(p => {
    const iconHtml = p.app ? appIcon(p.app, native) : `<span class="app-letter">${e(p.name.slice(0, 1).toUpperCase())}</span>`;
    return `<button class="rank-item hw-rank-item" data-process="${p.pid}" data-identity="${e(p.identity)}">${iconHtml}<span class="rank-copy"><span class="rank-heading"><strong>${e(p.name)}</strong><span>${p.cpuReady ? percent(p.cpu) : t("采样中")}</span></span><span class="rank-track"><i style="transform:scaleX(${p.cpu / max})"></i></span></span></button>`;
  }).join("") || unavailable(state.snapshot?.processError ? t("无法读取进程") : t("等待进程采样"));
  return hwPanel(t("CPU 活跃进程"), "layers", `<div class="rank-list hw-rank-list">${rows}</div>`, "cpu", { info: t("单核占满为 100%；这不是 App 功耗排名。") });
}
function hwAppSummary(state: ViewState, apps: AppUsage[]): string {
  const max = Math.max(1, ...apps.map(app => app.memory));
  const native = isMac(state);
  const rows = apps.slice(0, 5).map(app => `<button class="rank-item hw-rank-item" data-app="${e(app.path)}">${appIcon(app.path, native)}<span class="rank-copy"><span class="rank-heading"><strong>${e(app.name)}</strong><span>${formatMemory(app.memory)}</span></span><span class="rank-track"><i style="transform:scaleX(${app.memory / max})"></i></span></span></button>`).join("") || unavailable(state.snapshot?.processError ? t("无法读取进程") : t("等待进程采样"));
  return hwPanel(t("App 内存占用"), "layers", `<div class="rank-list hw-rank-list">${rows}</div>`, "memory", { info: isMac(state) ? t("按 App 包归并进程的物理内存占用。") : t("按可执行文件路径归并进程的常驻内存占用。") });
}
function hwMemoryComposition(state: ViewState): string {
  const m = state.snapshot!.memory;
  const items: [string, number, string][] = isMac(state) ? [[t("App 内存"), m.app, "1"], [t("联动内存"), m.wired, "2"], [t("已压缩"), m.compressed, "3"], [t("可用"), m.available, "0"]] : [[t("已使用"), m.used, "1"], [t("可用"), m.available, "0"]];
  const segments: string[] = [];
  let offset = 0;
  for (const [, bytes, color] of items) {
    const portion = m.total ? bytes / m.total * 100 : 0;
    segments.push(`<circle class="ring-${color}" cx="60" cy="60" r="48" pathLength="100" stroke-dasharray="${portion} ${100 - portion}" stroke-dashoffset="${-offset}"/>`);
    offset += portion;
  }
  const body = m.error || !m.total ? unavailable(m.error || t("不可用")) : `<div class="memory-composition"><div class="memory-ring"><svg viewBox="0 0 120 120" aria-hidden="true">${segments.join("")}</svg><div><strong>${percent(m.used / m.total * 100)}</strong><span>${t("已使用")}</span></div></div><dl class="ring-legend">${items.map(([name, bytes, color]) => `<div><dt><i class="legend-dot ring-${color}"></i>${name}</dt><dd>${formatMemory(bytes)}</dd></div>`).join("")}</dl></div>`;
  return hwPanel(t("内存构成"), "memory", body, "memory", { extra: "summary-card", info: t("可用空间包含可回收部分；缓存单独列于内存详情。") });
}
function facts(items: [string, string][]): string { return `<dl class="fact-list">${items.map(([label, content]) => `<div><dt>${e(label)}</dt><dd>${content}</dd></div>`).join("")}</dl>`; }

function temperatureFact(state: ViewState, component: "cpu" | "gpu"): [string, string] {
  const value = state.snapshot!.sensors.temperatureSummary[component];
  const reading = value == null ? t("暂无读数") : `${value.toFixed(1)} °C`;
  return [t("通道最高温度"), `<button type="button" class="component-temperature" data-page="sensors" title="${t("查看传感器通道")}">${e(reading)}${icon("chevron")}</button>`];
}

function cpuView(state: ViewState): string {
  const s = state.snapshot!, c = s.cpu, m = state.info?.machine;
  const sourceNote = isMac(state) ? t("来源：Mach host_processor_info。总使用率按所有逻辑核心的时钟增量加权计算。") : t("来源：操作系统逐核 CPU 时间计数。总使用率按所有逻辑核心的时间增量加权计算；Linux I/O 等待计为空闲。");
  const busiest = c.ready && c.cores.length ? c.cores.reduce((best, v, idx) => v > best.v ? { v, idx } : best, { v: -1, idx: 0 }) : null;
  const chipSub = m?.physicalCPUs && m?.logicalCPUs ? t("{{physical}} 物理核心 · {{logical}} 逻辑核心", { physical: m.physicalCPUs, logical: m.logicalCPUs }) : (m?.logicalCPUs ? `${m.logicalCPUs}` : "—");
  const hero = `<div class="hw-hero"><div class="detail-value hw-hero-value">${cpuValue(c)}</div>${hwBreakdown([{ label: t("用户"), value: c.ready ? percent(c.user) : "—", dot: "primary" }, { label: t("系统"), value: c.ready ? percent(c.system) : "—", dot: "secondary" }, { label: t("空闲"), value: c.ready ? percent(Math.max(0, 100 - c.usage)) : "—", dot: "muted" }])}</div>${hwStackedBar(c.ready ? [{ pct: c.user, tone: "primary" }, { pct: c.system, tone: "secondary" }] : [])}${chart(state, "cpu", t("CPU 使用率"))}`;
  const cpuStats = trendStats(state, "cpu");
  const specCard = hwPanel(t("处理器规格"), "cpu", `<div class="hw-chip-hero"><span class="hw-chip-die" aria-hidden="true">${e(chipBadge(m?.chip || "", "CPU"))}</span><div class="hw-chip-meta"><strong>${e(m?.chip || "—")}</strong><span>${e(chipSub)}</span></div></div>${facts([[t("范围平均"), cpuStats.average], [t("范围峰值"), cpuStats.peak], [t("核心负载最高"), busiest ? `${t("核心")} ${busiest.idx + 1} · ${percent(busiest.v)}` : "—"], ...(isMac(state) ? [temperatureFact(state, "cpu")] : [])])}`, "cpu", { info: isMac(state) ? t("组件温度由 AppleSMC 已知机型映射读取，未映射或无效读数显示为不可用。") : undefined });
  const coresBody = c.ready
    ? `<div class="hw-core-spectrum${c.cores.length > 16 ? " is-dense" : ""}" style="--core-count:${Math.min(c.cores.length, 16)}">${c.cores.map((v, i) => {
      const h = Math.max(4, Math.min(100, v));
      const cls = v >= 30 ? " is-hot" : v === 0 ? " is-idle" : "";
      return `<div class="hw-core-col${cls}" title="${e(`${t("核心")} ${i + 1} · ${percent(v)}`)}"><span class="hw-core-pct">${v > 0 && v < 1 ? percent(v) : `${Math.round(v)}%`}</span><div class="hw-core-well"><span class="hw-core-fill" style="height:${h.toFixed(1)}%"></span></div><span class="hw-core-id">C${i + 1}</span></div>`;
    }).join("")}</div>`
    : unavailable(c.error ? t("不可用") : t("等待第二个 CPU 样本"));
  const coresMeta = c.cores.length ? t("{{count}} 逻辑核心实时分布", { count: c.cores.length }) : "";
  return `${c.error ? notice(c.error) : ""}<div class="detail-grid">${hwPanel(t("处理器使用率"), "activity", hero, "cpu", { extra: "span-two", info: sourceNote })}${specCard}${hwPanel(t("各逻辑核心负载"), "grid", coresBody, "cpu", { extra: "span-two", meta: coresMeta })}${hwCpuSummary(state, s.topCPU)}</div>${hwFooter(sourceNote, t("点击进程可定位至活动列表"))}`;
}

function memoryView(state: ViewState): string {
  const m = state.snapshot!.memory;
  if (m.error || !m.total) return empty(t("内存暂不可用"), m.error || t("不可用"));
  const sourceNote = isMac(state) ? t("来源：Mach host_statistics64 与 sysctl。已用 = App + 联动 + 压缩；App = 活跃 + 非活跃 + 推测页 − 可清除 − 文件页。内存使用二进制 GiB/MiB，磁盘容量使用十进制 GB/MB。") : t("已用 = 总物理内存 − 系统报告的可用内存。Linux 包含可回收缓存的可用估计，Windows 使用可用物理页；交换空间在 Windows 表示页面文件。内存使用 GiB/MiB。");
  const total = m.total;
  const brk = isMac(state)
    ? [{ label: t("App 内存"), value: formatMemory(m.app), dot: "primary" as const }, { label: t("联动内存"), value: formatMemory(m.wired), dot: "secondary" as const }, { label: t("已压缩"), value: formatMemory(m.compressed), dot: "tertiary" as const }]
    : [{ label: t("已使用"), value: formatMemory(m.used), dot: "primary" as const }, { label: t("可用"), value: formatMemory(m.available), dot: "muted" as const }];
  const segs = isMac(state)
    ? [{ pct: (m.app / total) * 100, tone: "primary" as const }, { pct: (m.wired / total) * 100, tone: "secondary" as const }, { pct: (m.compressed / total) * 100, tone: "tertiary" as const }]
    : [{ pct: (m.used / total) * 100, tone: "primary" as const }];
  const pressure = m.pressure === "unavailable" ? "" : badge(`${t("内存压力：")}${t(m.pressure)}`, m.pressure === "normal" ? "" : "warning");
  const hero = `<div class="hw-hero"><div class="detail-value hw-hero-value">${value(memoryParts(m.used))}<span class="value-total">/ ${formatMemory(m.total)}</span>${pressure}</div>${hwBreakdown(brk)}</div>${hwStackedBar(segs)}${chart(state, "memory", t("物理内存使用率"))}`;
  const detailStats = `<div class="hw-stat-pair"><div class="hw-stat-box"><span>${t("可用")}</span><strong>${formatMemory(m.available)}</strong></div><div class="hw-stat-box"><span>${t("已使用交换空间")}</span><strong>${m.swapError ? "—" : formatMemory(m.swapUsed)}</strong></div></div>`;
  const detailFacts = facts([...(isMac(state) ? [[t("App 内存"), formatMemory(m.app)], [t("联动内存"), formatMemory(m.wired)], [t("压缩占用"), formatMemory(m.compressed)]] as [string, string][] : []), ...(state.info?.machine.platform !== "windows" ? [[t("文件缓存与可清除页"), formatMemory(m.cached)]] as [string, string][] : []), [t("交换空间总量"), m.swapError ? unavailable(m.swapError) : formatMemory(m.swapTotal)]]);
  return `<div class="detail-grid">${hwPanel(t("内存使用"), "activity", hero, "memory", { extra: "span-two", info: sourceNote })}${hwMemoryComposition(state)}${hwPanel(t("内存详情"), "grid", `${detailStats}${detailFacts}`, "memory", { extra: "span-two" })}${hwAppSummary(state, state.snapshot!.topMemory)}</div>${hwFooter(sourceNote, t("点击 App 可定位至进程列表"))}`;
}

function gpuView(state: ViewState): string {
  const g = state.snapshot!.gpu;
  if (!g.available) return empty(t("GPU 性能暂不可用"), g.error);
  const infoNote = isMac(state) ? t("显示首个提供完整计数的 GPU。硬件与 macOS 版本变化可能导致此接口不可用。") : t("Linux 优先显示首个提供计数的 AMD GPU，否则查询 NVIDIA 的首个 GPU。Windows 查询 NVIDIA 首个 GPU。驱动未提供的计数显示不可用。");
  const gpuStats = trendStats(state, "gpu");
  const hero = `<div class="hw-hero"><div class="detail-value hw-hero-value">${metricValue(g.usage, "%")}</div>${hwBreakdown([{ label: t("已用内存"), value: formatMemory(g.memory), dot: "primary" }, { label: t("范围平均"), value: gpuStats.average }, { label: t("范围峰值"), value: gpuStats.peak }])}</div>${hwStackedBar([{ pct: g.usage, tone: "primary" }])}${chart(state, "gpu", t("GPU 使用率"))}`;
  const gpuCores = state.info?.machine.gpuCores;
  const specSub = gpuCores != null ? t("{{count}} GPU 核心", { count: gpuCores }) : g.source;
  const specCard = hwPanel(t("采集信息"), "gpu", `<div class="hw-chip-hero"><span class="hw-chip-die" aria-hidden="true">${e(chipBadge(g.name, "GPU"))}</span><div class="hw-chip-meta"><strong>${e(g.name || "GPU")}</strong><span>${e(specSub)}</span></div></div>${facts([[t("来源"), e(g.source)], [t("计数"), isMac(state) ? "Device Utilization %" : g.source === "AMD sysfs" ? "gpu_busy_percent" : "utilization.gpu"], [t("内存"), isMac(state) ? "In use system memory" : "VRAM used"], ...(isMac(state) ? [temperatureFact(state, "gpu")] : [])])}`, "gpu", { info: infoNote });
  return `<div class="detail-grid">${hwPanel(g.name || "GPU", "activity", hero, "gpu", { extra: "span-two" })}${specCard}</div>${hwFooter(infoNote)}`;
}

function diskView(state: ViewState): string {
  const d = state.snapshot!.disk;
  const capacityOK = !d.capacityError && d.volume.total > 0;
  const portion = capacityOK ? (1 - d.volume.available / d.volume.total) : 0;
  const ioNote = isMac(state) ? t("I/O 包含外置存储和系统报告的块设备；累计计数从驱动启动计起。APFS 容量只读数据卷一次。") : t("Windows 汇总固定磁盘卷的 I/O；Linux 汇总硬件块设备，排除分区和虚拟叠加设备。容量只读取用户主目录所在文件系统，不叠加各卷。");
  const capHero = !capacityOK ? unavailable(t("不可用")) : `<div class="hw-hero"><div class="detail-value hw-hero-value">${value(capacityParts(d.volume.available))}<span class="value-total">/ ${formatCapacity(d.volume.total)}</span></div>${hwBreakdown([{ label: t("不可用"), value: formatCapacity(Math.max(0, d.volume.total - d.volume.available)), dot: "primary" }, { label: t("剩余"), value: `${(100 * (1 - portion)).toFixed(1)}%`, dot: "muted" }])}</div>${hwStackedBar([{ pct: portion * 100, tone: "primary" }])}${facts([[t("文件系统"), e(d.volume.format)], [t("挂载位置"), `<span class="path">${e(d.volume.mount)}</span>`]])}`;
  const trayBody = `<div class="tray-preview hw-tray-preview">${icon("disk")}<strong>${capacityOK ? formatCapacity(d.volume.available) : "—"}</strong></div><p class="body-copy">${t("关闭窗口后，容量仍会在菜单栏持续更新。")}</p><button class="secondary-button" data-action="hide">${icon("hide")}${t("收起到菜单栏")}</button>`;
  const read = d.error ? "—" : formatBytes(d.readBytes);
  const written = d.error ? "—" : formatBytes(d.writeBytes);
  const waiting = d.error ? t("不可用") : t("采样中");
  const ioBody = `<div class="hw-hero hw-hero-compact">${hwBreakdown([{ label: t("读取"), value: d.ready ? formatRate(d.readRate) : waiting, dot: "primary" }, { label: t("写入"), value: d.ready ? formatRate(d.writeRate) : waiting, dot: "secondary" }, { label: t("累计写入"), value: written }])}</div>${chart(state, "diskRead", t("磁盘读取与写入"), 0, "diskWrite")}`;
  const statFacts = facts([[t("容量"), t("用户主目录所在卷")], [t("I/O 范围"), isMac(state) ? t("所有块存储驱动") : t("系统磁盘计数")], [t("累计读取"), read], [t("累计写入"), written]]);
  return `${d.capacityError ? notice(d.capacityError) : ""}${d.error ? notice(d.error) : ""}<div class="detail-grid">${hwPanel(t("剩余可写空间"), "disk", capHero, "disk", { extra: "span-two" })}${hwPanel(t("常驻菜单栏"), "menubar", trayBody, "disk", { info: `${t("每")} ${state.info?.diskRefreshSeconds || 30} ${t("秒采集容量。可写空间不含系统可能回收的空间。")}` })}${hwPanel(t("磁盘吞吐"), "activity", ioBody, "disk", { extra: "span-two" })}${hwPanel(t("统计口径"), "layers", statFacts, "disk", { info: ioNote })}</div>${hwFooter(ioNote)}`;
}

function networkView(state: ViewState): string {
  const n = state.snapshot!.network;
  const available = hasNetworkCounters(n);
  const waiting = available ? t("采样中") : t("不可用");
  const sourceNote = isMac(state) ? t("来源：路由接口表 NET_RT_IFLIST2 的 64 位计数。新出现或重置的接口先建立基线，随后显示速率。") : t("Windows 使用 GetIfEntry2，Linux 使用 /proc/net/dev 与 sysfs 设备标识。汇总硬件接口，所有接口单独列出；新接口或计数重置后重新建立基线。");
  const speedBody = `<div class="dual-value hw-dual-value"><div><p><i class="hw-brk-dot is-primary" aria-hidden="true"></i>${t("下载")}</p><div class="detail-value hw-hero-value">${value(n.ready ? rateParts(n.download) : null, waiting)}</div></div><div><p><i class="hw-brk-dot is-secondary" aria-hidden="true"></i>${t("上传")}</p><div class="detail-value hw-hero-value">${value(n.ready ? rateParts(n.upload) : null, waiting)}</div></div></div>${chart(state, "download", t("网络下载与上传"), 0, "upload")}`;
  const totalBody = `<div class="hw-stat-pair"><div class="hw-stat-box"><span>${t("已接收")}</span><strong>${available ? formatBytes(n.received) : "—"}</strong></div><div class="hw-stat-box"><span>${t("已发送")}</span><strong>${available ? formatBytes(n.sent) : "—"}</strong></div></div>${facts([[t("汇总接口"), isMac(state) ? t("en* 物理接口") : t("系统识别的硬件接口")]])}`;
  const tableBody = `<table><thead><tr><th>${t("接口")}</th><th>${t("状态")}</th><th>${t("下载")}</th><th>${t("上传")}</th><th>${t("已接收")}</th><th>${t("已发送")}</th></tr></thead><tbody>${n.interfaces.map(item => `<tr><td><strong>${e(item.name)}</strong>${item.included ? `<span class="inline-note">${t("计入汇总")}</span>` : ""}</td><td>${item.up ? badge(t("启用")) : `<span class="muted">${t("未启用")}</span>`}</td><td>${item.ready ? formatRate(item.download) : "—"}</td><td>${item.ready ? formatRate(item.upload) : "—"}</td><td>${formatBytes(item.received)}</td><td>${formatBytes(item.sent)}</td></tr>`).join("")}</tbody></table>`;
  return `${n.error ? notice(n.error) : ""}<div class="detail-grid">${hwPanel(t("网络速度"), "activity", speedBody, "network", { extra: "span-two", info: sourceNote })}${hwPanel(t("累计流量"), "network", totalBody, "network", { info: t("VPN、桥接与虚拟接口单独列出，避免重复累计同一份流量。") })}</div>${hwPanel(t("网络接口"), "layers", tableBody, "network", { extra: "hw-table-card" })}${hwFooter(sourceNote)}`;
}

function energyView(state: ViewState): string {
  const b = state.snapshot!.battery;
  if (b.error) return empty(t("电池暂不可用"), b.error) + powerView(state);
  const powerNote = isMac(state) ? t("电池功率按电压 × 瞬时电流计算。温度是电池温度，不是 CPU 温度。") : t("Windows 显示系统电池状态；Linux 显示 sysfs 中首个系统电池，并读取驱动提供的功率、健康度与温度。温度是电池温度。");
  const maximum = isMac(state) && state.care?.maximumCapacity;
  const hottest = state.snapshot!.sensors?.temperatureSummary?.battery;
  const temperature = hottest ?? b.temperature;
  const wattsText = b.watts != null ? `${Math.abs(b.watts).toFixed(1)} W` : "—";
  const wattsDir = b.watts ? (b.watts > 0 ? t("（充入）") : t("（输出）")) : "";
  const batteryHero = `<div class="hw-hero"><div class="detail-value hw-hero-value">${metricValue(b.percent, "%")}${badge(b.charging ? t("正在充电") : b.externalPower ? t("已连接电源") : t("使用电池"))}</div>${hwBreakdown([{ label: b.charging ? t("充满还需") : t("预计剩余"), value: batteryTime(state) }, { label: maximum ? t("系统最大容量") : isMac(state) && b.health != null ? t("原始容量比") : t("健康度"), value: maximum ? `${maximum}%` : b.health != null ? percent(b.health) : "—" }, { label: t("循环次数"), value: b.cycles == null ? "—" : String(b.cycles) }])}</div>${hwStackedBar([{ pct: b.percent, tone: "primary" }])}${chart(state, "battery", t("电池电量"))}`;
  const powerInfoBody = isMac(state) ? facts([
    [t("供电状态"), b.externalPower ? t("外部电源") : t("电池")],
    [t("适配器额定功率"), b.externalPower && b.adapterWatts != null ? `${b.adapterWatts} W` : "—"],
    [t("电源输入"), b.externalPower && b.inputWatts != null ? `${b.inputWatts.toFixed(2)} W` : "—"],
    [t("电池充放电功率"), wattsText + wattsDir],
    [t("系统负载"), b.systemWatts != null ? `${b.systemWatts.toFixed(2)} W` : "—"],
    [hottest != null ? t("电池最高温度") : t("电池温度"), temperature != null ? `${temperature.toFixed(1)} °C` : "—"],
    [t("电池电压"), b.volts != null ? `${b.volts.toFixed(2)} V` : "—"],
    [t("电池电流"), b.amps != null ? `${b.amps.toFixed(2)} A` : "—"],
  ]) : `<div class="hw-stat-pair"><div class="hw-stat-box"><span>${t("电池充放电功率")}</span><strong>${wattsText}${wattsDir ? `<small class="hw-stat-sub">${e(wattsDir)}</small>` : ""}</strong></div><div class="hw-stat-box"><span>${t("系统负载")}</span><strong>${b.systemWatts != null ? `${b.systemWatts.toFixed(1)} W` : "—"}</strong></div></div>${facts([[t("供电状态"), b.externalPower ? t("外部电源") : t("电池")], [t("电池温度"), b.temperature != null ? `${b.temperature.toFixed(1)} °C` : "—"]])}`;
  const sysPowerBody = b.systemWatts != null
    ? `<div class="hw-hero"><div class="detail-value hw-hero-value">${metricValue(b.systemWatts, "W", 1)}</div></div>${chart(state, "power", t("系统负载功率"), 0)}`
    : unavailable(t("当前硬件未提供系统功率遥测"));
  const careInfo = state.care?.backend === "smc-firmware"
    ? t("通过硬件 SMC 固件限充，睡眠时也保持生效。建议在系统电池设置中关闭「优化电池充电」。")
    : state.care?.backend === "smc-inhibit"
      ? t("通过硬件 SMC 开关维持上限，保持 RockshinOps 运行生效，正常退出自动恢复充电。建议在系统电池设置中关闭「优化电池充电」。")
      : t("使用 macOS 系统限充。接电后可临时充满，系统有时也会充满以校准电量。");
  const care = isMac(state) && b.present ? hwPanel(t("电源管理"), "energy", chargeManagement(state), "energy", {
    extra: "charge-card",
    info: state.prefs?.preferences?.chargeManagement ? careInfo : undefined,
  }) : "";
  if (!b.present) return empty(t("未检测到内置电池"), t("当前设备未报告内置电池；进程 CPU 活动仍可查看。")) + powerView(state);
  const hero = hwPanel(t("电池"), "battery", batteryHero, "memory", { extra: "span-two", info: maximum ? t("系统最大容量来自 macOS 系统信息。") : isMac(state) && b.health != null ? t("原始容量比为当前满充容量与设计容量之比。") : undefined });
  const loadSource = b.systemWatts == null ? undefined
    : b.powerTelemetry === "AppleSMC" ? t("系统负载来自 AppleSMC 的 PSTR 传感器。")
    : b.powerTelemetry === "AppleSmartBattery" ? t("来自 AppleSmartBattery 的 PowerTelemetryData.SystemLoad 硬件遥测，非插座测量值。")
    : undefined;
  const load = hwPanel(t("系统负载功率"), "activity", sysPowerBody, "energy", { extra: "span-two", info: loadSource });
  const powerInfo = hwPanel(t("电源信息"), "energy", powerInfoBody, "energy", { extra: "power-info", info: powerNote });
  const cpu = hwCpuSummary(state, state.snapshot!.topCPU);
  return care
    ? `<div class="detail-grid energy-grid">${hero}${care}${load}${powerInfo}${cpu}<div class="sleep-details">${powerView(state)}</div></div>`
    : `<div class="detail-grid">${hero}${powerInfo}${load}${cpu}</div>${powerView(state)}`;
}

const assertionLabels: Record<string, string> = {
  PreventUserIdleSystemSleep: "阻止系统空闲睡眠", NoIdleSleepAssertion: "阻止系统空闲睡眠",
  PreventUserIdleDisplaySleep: "阻止显示器空闲睡眠", NoDisplaySleepAssertion: "阻止显示器空闲睡眠",
  InternalPreventDisplaySleep: "系统暂缓关闭显示器",
  PreventSystemSleep: "阻止系统睡眠（仅接电源时）", UserIsActive: "用户操作，短暂保持唤醒",
  PreventDiskIdle: "阻止磁盘空闲", NetworkClientActive: "网络活动保持唤醒", BackgroundTask: "后台任务保持唤醒",
  ApplePushServiceTask: "推送服务保持唤醒", ExternalMedia: "外接存储保持唤醒",
};

function powerView(state: ViewState): string {
  const { powerAssertions: p, updatedAt } = state.snapshot!;
  const held = (since: string | null) => {
    if (!since) return "—";
    const seconds = (Date.parse(updatedAt) - Date.parse(since)) / 1000;
    return seconds < 60 ? t("不到 1 分钟") : duration(seconds);
  };
  const label = (type: string) => assertionLabels[type] ? t(assertionLabels[type]!) : type;
  const counts = new Map<string, number>();
  for (const a of p.items) counts.set(label(a.type), (counts.get(label(a.type)) || 0) + 1);
  const summary = counts.size ? `<ul class="assertion-summary">${[...counts].map(([name, count]) => `<li><span>${e(name)}</span><strong>${count} <small>${t("个请求")}</small></strong></li>`).join("")}</ul>` : `<p class="muted">${t("目前没有进程阻止睡眠。")}</p>`;
  const summaryPanel = p.error ? unavailable(p.error) : summary;
  const rows = p.items.map(a => `<tr><td><span class="connection-process" title="${e(a.app || a.process)}">${processAppIcon(a.app, isMac(state))}<span>${e(a.process || "—")}<small>PID ${a.pid}</small></span></span></td><td><span title="${e(a.type)}">${e(label(a.type))}</span></td><td><span>${e(a.name || "—")}</span>${a.details ? `<p class="muted">${e(a.details)}</p>` : ""}</td><td>${held(a.since)}</td></tr>`).join("");
  const list = p.error || !rows ? "" : `<div class="table-section assertion-section"><h3>${t("保持唤醒的进程")}</h3><table class="assertion-table"><colgroup><col><col><col><col></colgroup><thead><tr><th>${t("进程")}</th><th>${t("请求")}</th><th>${t("原因")}</th><th>${t("已持续")}</th></tr></thead><tbody>${rows}</tbody></table></div>`;
  const sleepNote = `${t("进程向系统提出的保持唤醒请求，只读展示；这些请求不保证阻止合盖睡眠。每")} ${state.info!.powerAssertionRefreshSeconds} ${t("秒更新。来源：")}${p.source}`;
  return `<section class="detail-card hw-card energy energy-sleep"><div class="hw-card-head"><div class="hw-card-title"><span class="hw-line-icon">${icon("power")}</span><h2>${t("睡眠与唤醒")}</h2></div>${p.error ? "" : hwInfo(sleepNote)}</div>${summaryPanel}${list}</section>${p.error ? "" : hwFooter(sleepNote)}`;
}

// Each section retains only its latest immutable IPC inputs and result.
// Snapshot-only footer updates and scroll-window shifts do not re-sort unchanged tables.
function cachedValue<T>(compute: (state: ViewState) => T, inputs: (state: ViewState) => unknown[]) {
  let hasValue = false;
  let previous: unknown[] = [];
  let value!: T;
  return (state: ViewState): T => {
    const next = inputs(state);
    if (!hasValue || next.length !== previous.length || next.some((item, i) => item !== previous[i])) {
      value = compute(state);
      previous = next;
      hasValue = true;
    }
    return value;
  };
}

function cachedMarkup(render: (state: ViewState) => string, inputs: (state: ViewState) => unknown[]) {
  return cachedValue(render, inputs);
}

const processNameCollator = new Intl.Collator();

const orderedProcesses = cachedValue(state => {
  const query = state.query.trim().toLowerCase();
  const target = state.processTarget;
  const result = (state.processes?.items || []).filter(p => {
    const inScope = state.processScope === "apps" ? !!p.app : state.processScope === "mine" ? p.own : state.processScope === "system" ? !p.own : !state.onlyMine || p.own;
    if (!inScope) return false;
    if (target) return "app" in target ? p.app === target.app : p.pid === target.pid && (!target.identity || p.identity === target.identity);
    return !query || `${p.name} ${p.pid} ${p.path}`.toLowerCase().includes(query);
  });
  const key = state.processOrder?.key ?? (state.sort === "name" || state.sort === "memory" || state.sort === "readRate" || state.sort === "writeRate" ? state.sort : "cpu");
  const descending = state.processOrder?.descending ?? (key !== "name");
  const missing = (p: Process) => key === "cpu" ? !p.cpuReady : key === "userId" ? p.userId < 0 : key === "threads" ? p.threads <= 0
    : (key === "readRate" || key === "writeRate") && !p.ioReady;
  return result.sort((a, b) => {
    const unavailable = Number(missing(a)) - Number(missing(b));
    if (unavailable) return unavailable;
    const order = key === "name" ? processNameCollator.compare(a.name, b.name) : a[key] - b[key];
    return order * (descending ? -1 : 1) || a.pid - b.pid;
  });
}, state => [
  state.processes?.items, state.query, state.processTarget, state.processScope,
  state.onlyMine, state.sort, state.processOrder?.key, state.processOrder?.descending,
]);

const cachedConnectionRows = cachedValue(state => {
  if (!state.connections) return [];
  return connectionRows(state.connections.items, state.processes?.items || [], state.query, state.connectionSort);
}, state => [
  state.connections?.items, state.processes?.items, state.query,
  state.connectionSort?.key, state.connectionSort?.direction,
  state.query.trim() ? i18n.language : "",
]);

function processIcon(process: Process, state: ViewState): string {
  return processAppIcon(process.app, isMac(state));
}

export function processSubtitle(state: ViewState): string {
  if (state.processError) return t("无法读取进程");
  if (!state.processes) return t("正在读取进程");
  const { items } = state.processes;
  const threads = items.every(p => p.threads > 0) ? items.reduce((sum, p) => sum + p.threads, 0).toLocaleString() : "—";
  return `${items.length} ${t("个进程")} · ${threads} ${t("个线程")}${state.paused ? ` · ${t("视图已暂停")}` : ""}`;
}

function activityFooter(state: ViewState, message: string, explanation: string): string {
  const snapshot = state.snapshot;
  return `<footer class="activity-footer"><span class="activity-source" title="${e(explanation)}">${e(message)}</span>${state.page === "processes" ? `<div class="activity-totals"><span class="total-cpu">CPU <b>${snapshot?.cpu?.ready ? percent(snapshot.cpu.usage) : "—"}</b></span><span class="total-memory">${t("内存")} <b>${snapshot?.memory?.total ? formatMemory(snapshot.memory.used) : "—"}</b></span><span class="total-power">${t("功率")} <b>${snapshot?.battery?.systemWatts != null ? snapshot.battery.systemWatts.toFixed(1) + " W" : "—"}</b></span></div>` : ""}</footer>`;
}

function tableSpacer(height: number, columns: number, key: string): string {
  return `<tr class="virtual-spacer" data-row-key="${key}" aria-hidden="true"><td colspan="${columns}" style="height:${height}px"></td></tr>`;
}

export function matchesSelection(state: ViewState, process: Pick<Process, "pid" | "identity">): boolean {
  return state.selectedProcess?.pid === process.pid && state.selectedProcess.identity === process.identity;
}

export function selectedProcess(state: ViewState) {
  return state.processes?.items.find(item => matchesSelection(state, item));
}

export function canQuit(process: Process): boolean {
  return process.pid > 1 && !!process.name && !!process.identity && process.identity !== "0";
}

const processTable = cachedMarkup(state => {
  const allRows = orderedProcesses(state);
  const window = windowRows(allRows, state.tableWindow), rows = window.rows;
  const columns: [string, string][] = [["名称", "name"], ["% CPU", "cpu"], ["% GPU", ""], ["内存", "memory"], ["功率", ""], ["线程", "threads"], ["CPU 时间", ""], ["PID", "pid"], ["用户", "userId"]];
  const processHeaders = columns.map(([label, key]) => `<th scope="col"${key ? ` aria-sort="${state.processOrder?.key === key ? state.processOrder.descending ? "descending" : "ascending" : "none"}"` : ""}>${key ? `<button class="activity-sort" data-process-sort="${key}">${t(label)}${state.processOrder?.key === key ? `<span class="sort-direction ${state.processOrder.descending ? "descending" : "ascending"}">${icon("chevron")}</span>` : ""}</button>` : t(label)}</th>`).join("");
  return rows.length ? `<table class="process-table activity-table${state.tableWindow ? " is-windowed" : ""}" aria-rowcount="${allRows.length + 1}" data-window-start="${window.start}"><thead><tr>${processHeaders}</tr></thead><tbody>${state.tableWindow ? tableSpacer(window.before, 9, "before") : ""}${rows.map((p, index) => `<tr aria-rowindex="${window.start + index + 2}" data-row-key="${p.pid}:${e(p.identity)}" data-identity="${e(p.identity)}" class="${matchesSelection(state, p) ? "selected" : ""} ${(window.start + index) % 2 ? "striped" : ""}" data-select-process="${p.pid}"><td><button class="connection-process" data-select-process="${p.pid}" aria-pressed="${matchesSelection(state, p)}" title="${e(p.path)}">${processIcon(p, state)}<span>${e(p.name)}</span></button></td><td>${p.cpuReady ? p.cpu.toFixed(1) : "—"}</td><td class="connection-unavailable">—</td><td>${formatMemory(p.memory)}</td><td class="connection-unavailable">—</td><td>${p.threads > 0 ? p.threads : "—"}</td><td class="connection-unavailable">—</td><td>${p.pid}</td><td>${p.userId < 0 ? "—" : p.userId}</td></tr>`).join("")}${state.tableWindow ? tableSpacer(window.after, 9, "after") : ""}</tbody></table>` : empty(t("没有匹配的进程"), t("试试其他名称，或查看完整进程列表。"));
}, state => [state.processes, state.query, state.processTarget, state.processScope, state.onlyMine, state.sort,
  state.processOrder?.key, state.processOrder?.descending, state.selectedProcess, isMac(state), i18n.language, state.tableWindow?.start, state.tableWindow?.count]);

function processView(state: ViewState): string {
  if (state.processError) return empty(t("无法读取进程"), state.processError, `<button data-action="refresh">${t("重试")}</button>`);
  if (!state.processes) return empty(t("正在读取进程"), t("进程采集独立于窗口绘制运行。"));
  const selected = selectedProcess(state);
  const missing = t("当前采集源未提供单进程 GPU、功率或 CPU 时间；用户列显示 UID。");
  const history = state.processHistory || [];
  const end = Date.parse(state.processes.updatedAt);
  const detail = state.selectedProcess == null ? "" : `<aside class="process-detail" aria-label="${t("进程详情")}">
    <div class="process-detail-heading">${selected ? processIcon(selected, state) : ""}<div><strong>${selected ? e(selected.name) : t("进程不可用")}</strong><p>PID ${state.selectedProcess.pid}${selected && selected.userId >= 0 ? ` · UID ${selected.userId}` : ""}</p></div><button class="icon-button" data-action="close-process" aria-label="${t("关闭详情")}" title="${t("关闭详情")}">${icon("close")}</button></div>
    ${state.processAction?.message && matchesSelection(state, state.processAction) ? `<p class="process-action-message ${state.processAction.error ? "error" : ""}" role="${state.processAction.error ? "alert" : "status"}">${e(state.processAction.message)}</p>` : ""}
    ${selected ? `<div class="process-detail-actions"><button data-action="quit-process" ${state.processAction?.busy || !canQuit(selected) || !["darwin", "linux"].includes(state.info?.machine.platform || "") ? "disabled" : ""} title="${state.info?.machine.platform === "windows" ? t("Windows 暂不支持请求正常退出，请使用强制退出。") : t("请求进程正常退出")}">${t("退出")}</button><button data-action="force-quit-process" ${state.processAction?.busy || !canQuit(selected) ? "disabled" : ""} class="destructive">${t("强制退出")}</button><button disabled aria-label="${t("可执行文件路径")}">${icon("folder")}</button></div>
    <div class="process-metrics"><div class="process-cpu"><header><span>CPU</span><strong>${selected.cpuReady ? percent(selected.cpu) : "—"}</strong></header>${dots(history, ["cpu"], end, 60, t("进程 CPU 历史"), 100, { columns: 42, rows: 6, radius: 1.7 })}</div><div class="process-memory"><header><span>${t("内存")}</span><strong>${formatMemory(selected.memory)}</strong></header>${dots(history, ["memory"], end, 60, t("进程内存历史"), 0, { columns: 42, rows: 6, radius: 1.7 })}</div></div>
    <h2>${t("详细信息")}</h2>${facts([[t("CPU 时间"), "—"], [t("启动时间"), "—"], [t("状态"), "—"], [t("线程"), selected.threads > 0 ? String(selected.threads) : "—"], [t("读取"), selected.ioReady ? formatRate(selected.readRate) : "—"], [t("写入"), selected.ioReady ? formatRate(selected.writeRate) : "—"]])}
    <h2>${t("父进程")}</h2><div class="process-parent"><span class="process-system-icon">${icon("settings")}</span><span>—</span></div>
    <h2>${t("命令")}</h2><p class="process-path" title="${e(selected.path)}">${e(selected.path || "—")}</p>` : `<p class="muted">${t("进程可能已退出或不再可见。")}</p>`}
  </aside>`;
  const table = processTable(state);
  return `<div class="activity-workspace process-layout ${state.selectedProcess == null ? "" : "has-detail"}"><div class="activity-scroll process-list">${table}</div>${detail}</div>${activityFooter(state, `${state.processes.skipped} ${t("个因权限或已退出未读取")}`, missing)}`;
}

export function connectionSubtitle(state: ViewState): string {
  if (!state.connections) return state.connectionError ? t("无法读取连接") : t("正在读取网络连接");
  const status = state.connectionError ? t("更新中断 · 上次数据") : state.paused ? t("视图已暂停") : timeLabel(state.connections.updatedAt);
  if (state.connectionMode === "ports") {
    const rows = filterPorts(listeningPorts(state.connections.items, state.processes?.items || []), state.query, state.portScope || "all");
    return `${t("{{count}} 条监听记录", { count: rows.length })} · ${status}`;
  }
  const total = state.connections.items.length;
  const count = state.query.trim() ? t("{{shown}} / {{total}} 个连接", { shown: cachedConnectionRows(state).length, total }) : t("{{count}} 个连接", { count: total });
  return `${count} · ${status}`;
}

const connectionView = cachedMarkup(state => {
  if (state.connectionError && !state.connections) return empty(t("无法读取连接"), state.connectionError, `<button data-action="refresh">${t("重试")}</button>`);
  if (!state.connections) return empty(t("正在读取网络连接"), t("读取当前权限可见的 TCP / UDP 套接字。"));
  const allRows = cachedConnectionRows(state);
  const window = windowRows(allRows, state.tableWindow), rows = window.rows;
  const missing = isMac(state) ? t("延迟为 TCP RTT；速率取两次采样差值。— 表示无样本或无法匹配。") : t("当前采集源未提供单连接延迟、速率及累计流量。");
  const headers = [t("进程"), t("主机"), t("服务"), t("协议"), t("状态"), t("延迟"), t("下载"), t("上传"), t("已接收"), t("已发送")];
  const keys: ConnectionSortKey[] = ["process", "host", "port", "protocol", "state", "rtt", "download", "upload", "received", "sent"];
  const headerCells = headers.map((header, i) => {
    const key = keys[i];
    const direction = state.connectionSort && state.connectionSort.key === key ? state.connectionSort.direction : "none";
    return `<th scope="col" aria-sort="${direction}"><button class="connection-sort" data-connection-sort="${key}">${header}${direction === "none" ? "" : `<span class="sort-direction ${direction}" aria-hidden="true">${icon("chevron")}</span>`}</button></th>`;
  }).join("");
  const localLabel = t("本地地址"), remoteLabel = t("远端地址"), unavailableLabel = t("暂不可用");
  const hints = [t("TCP 平均往返时间，不是 ping 延迟。"), t("本次采样窗口内的平均接收速率。"), t("本次采样窗口内的平均发送速率。"), t("系统报告的该套接字累计接收字节数。"), t("系统报告的该套接字累计发送字节数。")];
  const statusLabels = new Map(rows.map(row => [row.state, ""]));
  for (const status of statusLabels.keys()) statusLabels.set(status, connectionStatus(status));
  const unavailableCell = `<td class="connection-unavailable" title="${e(missing)}" aria-label="${unavailableLabel}">—</td>`;
  const metricCell = (value: number | null | undefined, format: (n: number) => string, hint: string) => value == null
    ? unavailableCell : `<td class="connection-metric" title="${e(hint)}">${format(value)}</td>`;
  return `${state.connectionError ? notice(`${t("更新中断 · 上次数据")} · ${state.connectionError}`) : ""}${state.connections.warning ? notice(state.connections.warning) : ""}${rows.length ? `<div class="activity-workspace"><div class="activity-scroll"><table class="connection-table activity-table${state.tableWindow ? " is-windowed" : ""}" aria-rowcount="${allRows.length + 1}" data-window-start="${window.start}" aria-label="${t("连接")}"><thead><tr>${headerCells}</tr></thead><tbody>${state.tableWindow ? tableSpacer(window.before, 10, "before") : ""}${rows.map((c, index) => {
    const endpoint = splitEndpoint(c.remote || c.local);
    const addresses = `${localLabel}: ${c.local} · ${remoteLabel}: ${c.remote || "—"} · ${c.family}`;
    const metrics = c.metrics;
    const cells = metricCell(metrics?.rtt, n => `${n.toFixed(1)} ms`, hints[0]!)
      + metricCell(metrics?.download, formatRate, hints[1]!)
      + metricCell(metrics?.upload, formatRate, hints[2]!)
      + metricCell(metrics?.received, formatBytes, hints[3]!)
      + metricCell(metrics?.sent, formatBytes, hints[4]!);
    return `<tr data-row-key="connection-${window.start + index}" aria-rowindex="${window.start + index + 2}" class="${(window.start + index) % 2 ? "striped" : ""}"><td><button class="connection-process" ${c.stale ? "disabled" : `data-process="${c.pid}" data-identity="${e(c.processIdentity || "")}"`} title="${e(c.process)} · PID ${c.pid}${c.path ? ` · ${e(c.path)}` : ""}">${c.path ? appIcon(c.path, isMac(state)) : `<span class="app-icon process-system-icon">${icon("settings")}</span>`}<span>${e(c.process || String(c.pid))}</span></button></td><td title="${e(addresses)}">${e(endpoint.host || "—")}</td><td class="connection-secondary" title="${e(c.remote || c.local)}">${e(endpoint.port || "—")}</td><td>${e(c.protocol)}</td><td class="connection-secondary" title="${e(c.state)}">${e(statusLabels.get(c.state)!)}</td>${cells}</tr>`;
  }).join("")}${state.tableWindow ? tableSpacer(window.after, 10, "after") : ""}</tbody></table></div></div>` : empty(t("没有匹配的连接"), t("当前权限下没有匹配的 TCP / UDP 记录，可调整搜索或刷新。"))}${activityFooter(state, missing, isMac(state) ? t("来源：本机 lsof 与 nettop。仅匹配 PID、协议和两端地址唯一对应的套接字，不提权、不解析远端域名、不主动探测。") : t("来源：Windows 系统连接表或 Linux procfs。只包含当前权限可见的套接字；进程归属可能不可见。不提权、不解析远端域名、不发起请求。"))}`;
}, state => [state.connections, state.processes, state.query, state.connectionSort?.key,
  state.connectionSort?.direction, state.connectionError, isMac(state), i18n.language, state.tableWindow?.start, state.tableWindow?.count]);

function groupApps(processes: Process[]): AppUsage[] {
  const groups = new Map<string, AppUsage>();
  for (const p of processes) {
    if (!p.app) continue;
    const app = groups.get(p.app) || { name: p.app.split(/[\\/]/).at(-1)!.replace(/\.app$/i, ""), path: p.app, processes: 0, cpu: 0, cpuReady: true, memory: 0 };
    app.processes++; app.cpu += p.cpu; app.memory += p.memory; app.cpuReady &&= p.cpuReady; groups.set(p.app, app);
  }
  return [...groups.values()];
}

function appsView(state: ViewState): string {
  const mode = isMac(state) ? `<div class="app-mode-toolbar"><div class="segmented"><button class="${!appUninstallStatus().installed ? "selected" : ""}" aria-pressed="${!appUninstallStatus().installed}" data-action="running-apps">${t("运行中的 App")}</button><button class="${appUninstallStatus().installed ? "selected" : ""}" aria-pressed="${appUninstallStatus().installed}" data-action="installed-apps">${t("已安装的 App")}</button></div></div>` : "";
  if (isMac(state) && appUninstallStatus().installed) return mode + installedAppsView(state.query);
  if (state.processError) return mode + empty(t("无法读取 App"), state.processError, `<button data-action="refresh">${t("重试")}</button>`);
  if (!state.processes) return mode + empty(t("正在读取运行中的 App"), t("将同一个 App 包中的进程归并显示。"));
  const query = state.query.trim().toLowerCase();
  const pidApp = /^\d+$/.test(query) ? state.processes.items.find(p => p.pid === Number(query))?.app : undefined;
  const apps = groupApps(state.processes.items).filter(app => app.path === pidApp || `${app.name} ${app.path}`.toLowerCase().includes(query));
  apps.sort((a, b) => state.sort === "name" ? a.name.localeCompare(b.name) : state.sort === "cpu" ? Number(b.cpuReady) - Number(a.cpuReady) || b.cpu - a.cpu : b.memory - a.memory);
  return mode + `<div class="result-summary"><span>${apps.length} ${t("个正在运行的 App")}</span><span>${(isMac(state) ? t("按 App 包路径归并 · 不含未启动的 App") : t("按可执行文件路径归并 · 仅含运行中的进程"))}</span></div>${apps.length ? `<div class="app-list"><div class="app-row app-head"><span>App</span><span>${t("物理占用")}</span><span>CPU</span><span>${t("进程")}</span></div>${apps.map(app => `<button class="app-row" data-app="${e(app.path)}">${appIcon(app.path, isMac(state))}<span class="app-name"><strong>${e(app.name)}</strong><small>${e(app.path)}</small></span><span>${formatMemory(app.memory)}</span><span>${app.cpuReady ? percent(app.cpu) : t("采样中")}</span><span>${app.processes}</span><span class="card-chevron">${icon("chevron")}</span></button>`).join("")}</div>` : empty(t("没有匹配的 App"), t("试试其他名称，或查看完整进程列表。"))}${note((isMac(state) ? t("只读查看运行状态。物理占用来自各进程 phys_footprint 之和；此页面不执行卸载或删除应用数据。") : t("只读查看运行状态。内存为各进程 RSS 之和，共享页可能重复计入；此页面不执行卸载或删除。")))}`;
}

function aboutView(state: ViewState): string {
  const i = state.info!, m = i.machine, s = state.snapshot!, disk = s.disk;
  const name = m.name || m.model || t("本机");
  const text = (value: string) => value ? e(value) : unavailable(t("不可用"));
  const cores = m.physicalCPUs > 0 ? String(m.physicalCPUs) + (m.performanceCores != null && m.efficiencyCores != null ? ` (${t("核心分布", { performance: m.performanceCores, efficiency: m.efficiencyCores })})` : "") : unavailable(t("不可用"));
  const bootTime = s.uptimeSeconds < 0 ? null : new Date(new Date(s.updatedAt).getTime() - s.uptimeSeconds * 1000);
  const section = (title: string, symbol: string, kind: string, rows: [string, string][]) => `<section class="about-section" data-kind="${kind}"><h2><span class="content-icon">${icon(symbol)}</span>${t(title)}</h2>${facts(rows)}</section>`;
  const displays: [string, string][] = i.displays.length ? i.displays.map(display => [display.primary ? t("主显示器") : display.name || t("显示器"), `${display.width} × ${display.height} @${display.scale}x`]) : [[t("显示器"), unavailable(t("不可用"))]];
  return `<div class="about-page">
    <section class="about-hero" aria-label="${t("这台电脑")}">
      <span class="machine-icon">${isMac(state) ? '<img src="appicon://localhost/computer" alt="">' : icon("about")}</span>
      <div class="about-identity"><h2>${e(name)}</h2><p>${text(m.chip)} · ${m.memory > 0 ? formatMemory(m.memory) : t("不可用")}</p>
        <div class="about-status"><span>${text(m.os)}${m.osBuild ? ` (${e(m.osBuild)})` : ""}</span><span>${t("已运行")} ${duration(s.uptimeSeconds)}</span></div>
      </div>
    </section>
    ${m.error ? notice(m.error) : ""}
    <div class="about-grid">
      ${section("硬件", "cpu", "hardware", [[t("型号"), text(m.name)], [t("型号标识"), text(m.model)], [t("芯片"), text(m.chip)], [t("CPU 核心"), cores], [t("GPU 核心"), m.gpuCores == null ? unavailable(t("不可用")) : String(m.gpuCores)], [t("内存"), m.memory > 0 ? formatMemory(m.memory) : unavailable(t("不可用"))], [t("架构"), text(m.architecture)], [t("序列号"), text(m.serialNumber)]])}
      ${section("软件", "about", "software", [[t("操作系统"), text(m.os)], [t("构建版本"), text(m.osBuild)], [t("内核"), text(m.kernel)], [t("电脑名称"), text(m.hostname)], [t("启动时间"), bootTime ? e(bootTime.toLocaleString(i18n.language, { dateStyle: "medium", timeStyle: "short" })) : unavailable()], [t("运行时间"), duration(s.uptimeSeconds)], [t("进程"), s.processError ? unavailable(s.processError) : String(s.processCount)], ["Go", e(i.goVersion)]])}
      ${section("显示器", "about", "display", displays)}
      ${section("存储", "disk", "storage", [[disk.volume.name || disk.volume.mount, disk.capacityError || !disk.volume.total ? unavailable(disk.capacityError || t("不可用")) : t("可写容量与总量", { available: formatCapacity(disk.volume.available), total: formatCapacity(disk.volume.total) })]])}
    </div>
  </div>`;
}

export function renderBody(state: ViewState): string {
  if (state.page === "clipboard") return clipboardView(state, state.query);
  if (state.page === "settings" || state.page === "menubar" || state.page === "cleanup" || state.page === "launcher" || state.page === "calculator") return "";
  if (!state.snapshot || !state.info) return empty(t("等待本机数据"), t("点击右上角刷新重新连接采集服务。"));
  switch (state.page) {
    case "overview": return overview(state);
    case "cpu": return cpuView(state);
    case "memory": return memoryView(state);
    case "gpu": return gpuView(state);
    case "disk": return diskView(state);
    case "network": return networkView(state);
    case "devices": return devicesView(state);
    case "energy": return energyView(state);
    case "sensors": return sensorsView(state.snapshot, state.info.machine.platform, state.history, state.range, state.info.refreshSeconds);
    case "processes": return processView(state);
    case "connections": return state.connectionMode === "ports" ? portsView(state) : connectionView(state);
    case "apps": return appsView(state);
    case "about": return aboutView(state);
  }
}
