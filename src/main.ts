import { t, i18n, ensureLanguage, resolveLanguage } from "./i18n";
import { appUninstallStatus, bindAppUninstall, syncAppSelection } from "./app-uninstall";
import { calculatorInputTransitions } from "./calculator-navigation";
import { isMyGo, locale, onLocaleChange } from "mygo-runtime";
import { Battery, Calculator, Clipboard, Devices, MenuBar, System, events, type Snapshot, type Trend } from "./mygo";
import { formatBytes, formatCapacity, formatMemory, formatRate, percent, timeLabel } from "./format";
import { icon } from "./icons";
import { bindChargeControls, receiveChargePolicy, syncChargeInputs } from "./charge-controller";
import { bindChartInspection } from "./chart-inspection";
import { mergeHistory, trendTime } from "./history";
import { updateLiveContent } from "./live-content";
import { PageContent } from "./page-content";
import { tableWindow } from "./table-window";
import { singleFlight } from "./single-flight";
import { installDropdown } from "./dropdown";
import { nextConnectionSort, type ConnectionSortKey } from "./connections";
import { preferencesStore } from "./preferences-store";
import type { CalculatorDraft } from "./react-pages";
import { createClipboardController } from "./clipboard-controller";
import { showClipboardPreview, showClipboardSnippetDialog } from "./clipboard-view";
import { createDevicesController } from "./devices-controller";
import { focusKeyOf, type PageController } from "./page-controller";
import { createPortsController } from "./ports-controller";
import { createSnapshotCoordinator } from "./snapshot-sync";
import { actionControls, canQuit, matchesSelection, selectedProcess, connectionSubtitle, processSubtitle, filterControls, hasNetworkCounters, metricPages, navigation, pages, renderBody, type Page, type ViewState } from "./views";

const el = (id: string) => document.getElementById(id)!;
const hasClipboardHistory = isMyGo() && navigator.userAgent.includes("Mac");
const state: ViewState = {
  page: "overview", prefs: preferencesStore.get(), info: null, snapshot: null, history: [], range: 60, paused: false,
  processes: null, connections: null, connectionSort: null, connectionMode: "all", portScope: "all", favoritePorts: [], portsLoaded: false, selectedProcess: null, processOrder: { key: "cpu", descending: true }, query: "", sort: "cpu", onlyMine: false,
  busy: false, processError: "", connectionError: "",
  devices: null, deviceBusy: "", deviceError: "", deviceNetworks: null, deviceVolumeDraft: null,
};
const calculatorDraft: CalculatorDraft = {
  expression: "",
  imports: [],
  finishImport(request) {
    if (calculatorDraft.imports[0] !== request) return false;
    calculatorDraft.imports.shift();
    render();
    return true;
  },
};
const reactPage = (page: Page) => ["settings", "menubar", "cleanup", "launcher", "calculator"].includes(page);
let reactPages: typeof import("./react-pages") | null = null;
let reactPageError = "";
const loadReactPages = singleFlight(async () => {
  if (reactPages || reactPageError) return;
  try { reactPages = await import("./react-pages"); }
  catch (reason) { reactPageError = String(reason); }
  if (reactPage(state.page)) render();
});
const initialLanguage = isMyGo() ? locale() : resolveLanguage(navigator.languages);
if (initialLanguage.startsWith("zh")) {
  void i18n.changeLanguage(initialLanguage);
}
document.documentElement.lang = initialLanguage;

let connectionTime = 0;
const readConnections = singleFlight(() => System.connections());
const readProcesses = singleFlight(() => System.processes());
let inspectionPreloadScheduled = false;
let stopped = false;
let renderedActions = "";
let renderedAboutLanguage = "";
let renderedAboutInfo: ViewState["info"] = null;
let navigationEpoch = 0;
let navigationTarget: { page: Page; query: string } | null = null;
let renderedBody = "";
let renderedPage: Page | null = null;
let renderFrame = 0;
let renderFilters = false;
const pageContent = new PageContent(el("page-body"));
let errorKind: "data" | "action" = "data";
el("navigation").innerHTML = navigation(hasClipboardHistory);
renderSidebarTools();
renderNavigation(state.page);
el("device-mark").innerHTML = icon("about");
const reactPageCallbacks = {
  openDiskAccess: () => { void openFullDiskAccessSettings(); },
  openChargeSettings: () => { void openChargeSettings(); },
  checkUpdates: () => { void System.checkForUpdates().catch(reason => error(`${t("无法打开更新窗口：")}${String(reason)}`, "action")); },
};
const devicesController = createDevicesController(
  {
    devices: () => Devices.devices(),
    refreshDevices: () => Devices.refreshDevices(),
    displayControls: force => Devices.displayControls(force),
    setDisplayLevel: (id, control, value) => Devices.setDisplayLevel(id, control, value),
    scanWiFi: () => Devices.scanWiFi(),
    deviceAction: (action, id, value) => Devices.deviceAction(action, id, value),
    openDeviceSettings: section => Devices.openDeviceSettings(section),
  },
  {
    state,
    isActive: () => state.page === "devices",
    canLoad: () => isMyGo() && !!state.info,
    render: () => render(),
  },
);
const clipboardController = createClipboardController(
  {
    history: query => Clipboard.clipboardHistory(query),
    copy: id => Clipboard.copyClipboardHistory(id),
    paste: (id, plain, version) => Clipboard.pasteClipboardHistory(id, plain, version),
    setPinned: (id, pinned) => Clipboard.setClipboardPinned(id, pinned),
    clear: () => Clipboard.clearClipboardHistory(),
    saveSnippet: (id, name) => Clipboard.saveClipboardSnippet(id, name),
    openAccessibility: async () => { await MenuBar.menuBarPermission("accessibility"); },
  },
  {
    state,
    isActive: () => state.page === "clipboard",
    isHidden: () => document.hidden,
    render: filters => render(filters),
    resetScroll: () => { el("content-scroll").scrollTop = 0; },
    clearBody: () => { el("page-body").replaceChildren(); renderedBody = ""; },
    focusSearch: () => { el("search").focus({ preventScroll: true }); },
    isCurrentEpoch: epoch => epoch === navigationEpoch,
    openSnippetDialog: showClipboardSnippetDialog,
    openPreview: showClipboardPreview,
    closeDialogs: () => { document.querySelector<HTMLDialogElement>(".clipboard-preview-dialog[open], .clipboard-snippet-dialog[open]")?.close(); },
    scheduleCopyFeedbackReset: (cb, ms) => window.setTimeout(cb, ms),
    cancelCopyFeedbackReset: timer => { window.clearTimeout(timer); },
    nextFrame: () => new Promise(resolve => requestAnimationFrame(() => resolve())),
  },
);
const portsController = createPortsController(
  {
    favoritePorts: () => System.favoritePorts(),
    saveFavoritePorts: ports => System.saveFavoritePorts(ports),
    copyPortAddress: address => System.copyPortAddress(address),
    terminatePortProcess: (pid, identity, port) => System.terminatePortProcess(pid, identity, port),
    refreshAfterTerminate: async () => { await System.refresh(); await loadProcesses(false, true); await connections(false, true); },
  },
  {
    state,
    render: filters => render(filters),
    confirm: prompt => window.confirm(prompt),
    inspectProcess: inspectPortProcess,
  },
);
const pageControllers = new Map<Page, PageController>([
  [devicesController.id, devicesController],
  [clipboardController.id, clipboardController],
  [portsController.id, portsController],
]);
preferencesStore.configureHooks({
  onChargePreferenceChange({ managementChanged, thresholdChanged, failed }) {
    if (!failed && managementChanged && state.page !== "energy") state.care = undefined;
    if ((managementChanged || thresholdChanged) && needsBatteryCare()) void loadBatteryCare(true);
  },
  onDisplayKeysSaved() { void devicesController.loadDisplays(false); },
  shouldRefreshTrayPreview: () => state.page === "settings",
});
preferencesStore.subscribe(() => {
  const hadPreferences = !!state.prefs?.preferences;
  state.prefs = preferencesStore.get();
  if (!hadPreferences && state.prefs.preferences) loadSettingsBattery();
  renderSidebarTools();
  if (state.page === "devices" || state.page === "energy") render();
});

function error(message: string, kind: "data" | "action" = "data") {
  errorKind = kind;
  el("connection-error").textContent = message;
  el("connection-error").hidden = !message;
}
let entranceTimer = 0;
function playEntrance() {
  const scroll = el("content-scroll");
  scroll.removeAttribute("data-entering");
  void scroll.offsetWidth;
  scroll.setAttribute("data-entering", "");
  clearTimeout(entranceTimer);
  entranceTimer = window.setTimeout(() => scroll.removeAttribute("data-entering"), 900);
}
function renderListFromTop(filters = false) {
  const scroll = el("page-body").querySelector<HTMLElement>(".activity-scroll") ?? el("content-scroll");
  scroll.scrollTop = 0;
  render(filters);
}
function render(filters = false) {
  renderFilters ||= filters;
  if (renderFrame) return;
  renderFrame = requestAnimationFrame(() => {
    renderFrame = 0;
    if (navigationTarget) return;
    const filters = renderFilters;
    renderFilters = false;
    renderNow(filters);
  });
}
function renderNow(filters = false) {
  if (navigationTarget) return;
  if (pageContent.page !== state.page) {
    reactPages?.unmountReactPage();
    renderedBody = pageContent.activate(state.page, renderedBody);
    renderedPage = renderedBody ? state.page : null;
  }
  const page = pages.find(p => p.id === state.page)!;
  const samePage = state.page === renderedPage;
  const activityScroll = samePage ? el("page-body").querySelector<HTMLElement>(".activity-scroll") : null;
  const activityPosition = activityScroll ? [activityScroll.scrollLeft, activityScroll.scrollTop] : null;
  // Read layout geometry before any DOM writes or entrance reflows.
  if (state.page === "processes" || state.page === "connections") {
    state.tableWindow = tableWindow(activityScroll?.scrollTop ?? 0, activityScroll?.clientHeight || el("page-body").clientHeight);
  }
  const focused = document.activeElement as HTMLElement | null;
  const focusArea = focused?.closest("#page-actions, #page-filters, #page-body");
  const focusKey = focusArea ? focusKeyOf(focused) : undefined;
  const title = t(page.title);
  let subtitle = state.snapshot ? `${!el("connection-error").hidden && errorKind === "data" ? t("更新中断 · 上次数据") : state.paused ? t("视图已暂停") : t("本机实时数据")} · ${timeLabel(state.snapshot.updatedAt)}` : t("等待本机数据");
  if (state.page === "settings" || state.page === "launcher") subtitle = t("更改会自动保存");
  if (state.page === "calculator") subtitle = t("与启动器共享 · 保存在本机");
  if (state.page === "clipboard") {
    const history = state.clipboardHistory;
    const bytes = history?.clipboardBytes ?? 0;
    subtitle = state.clipboardMode !== "snippets" && history?.clipboardLimit
      ? t("已用 {{used}} / {{limit}} · 保存在本机", { used: bytes < 1024 ** 2 ? formatBytes(bytes) : formatMemory(bytes), limit: formatMemory(history.clipboardLimit) })
      : t("保存在本机");
  }
  if (state.page === "menubar") subtitle = t("管理系统菜单栏图标、分区与外观");
  if (state.page === "about" && state.info) subtitle = state.info.machine.name || state.info.machine.model;
  if (state.page === "connections") subtitle = connectionSubtitle(state);
  if (state.page === "devices") subtitle = `${t("Wi-Fi、蓝牙、外接显示器与声音输出")}${state.devices?.updatedAt ? ` · ${timeLabel(state.devices.updatedAt)}` : ""}`;
  if (state.page === "processes") subtitle = processSubtitle(state);
  if (el("page-title").textContent !== title) el("page-title").textContent = title;
  if (el("page-subtitle").textContent !== subtitle) el("page-subtitle").textContent = subtitle;
  if (el("content-scroll").dataset.page !== state.page) {
    el("content-scroll").dataset.page = state.page;
    el("content-scroll").parentElement!.dataset.page = state.page;
    playEntrance();
  }
  const actions = actionControls(state);
  if (renderedActions !== actions) { el("page-actions").innerHTML = actions; renderedActions = actions; }
  if (filters) {
    const html = filterControls(state);
    el("page-filters").innerHTML = html;
    el("page-filters").hidden = !html;
  }
  if (reactPage(state.page)) {
    renderedBody = "";
    renderedPage = null;
    if (reactPages) {
      reactPages.renderReactPage(el("page-body"), state, reactPageCallbacks, calculatorDraft, hasClipboardHistory);
      snapshotCoordinator.markRendered(state.page, state.snapshot?.battery, true, state.snapshot?.disk);
    } else {
      snapshotCoordinator.markRendered(state.page, state.snapshot?.battery, false, state.snapshot?.disk);
      el("page-body").textContent = reactPageError ? `${t("页面加载失败，请重试。")} ${reactPageError}` : t("正在加载页面…");
      void loadReactPages();
    }
  } else {
    snapshotCoordinator.markRendered(state.page, state.snapshot?.battery, false, state.snapshot?.disk);
    reactPages?.unmountReactPage();
    const body = renderBody(state);
    const about = el("page-body").querySelector(".about-page");
    if (state.page === "about" && about && renderedAboutLanguage === i18n.language && renderedAboutInfo === state.info && body.includes('class="about-page"')) {
      const template = document.createElement("template");
      template.innerHTML = body;
      const currentValues = about.querySelectorAll(".about-status span, .about-section dt, .about-section dd");
      const nextValues = template.content.querySelectorAll(".about-status span, .about-section dt, .about-section dd");
      if (currentValues.length === nextValues.length) {
        currentValues.forEach((value, index) => {
          if (value.innerHTML !== nextValues[index]!.innerHTML) value.innerHTML = nextValues[index]!.innerHTML;
        });
      } else el("page-body").innerHTML = body;
    } else if (body !== renderedBody) {
      const live = metricPages.includes(state.page) || ["processes", "connections", "devices", "clipboard"].includes(state.page) || (state.page === "apps" && !appUninstallStatus().installed);
      if (live && renderedPage === state.page) updateLiveContent(el("page-body"), body);
      else el("page-body").innerHTML = body;
    }
    if (state.page === "energy") syncChargeInputs(el("page-body"));
    pageControllers.get(state.page)?.onAfterRender?.(el("page-body"));
    renderedPage = state.page;
    renderedAboutLanguage = state.page === "about" ? i18n.language : "";
    renderedAboutInfo = state.page === "about" ? state.info : null;
    renderedBody = body;
    if (state.page === "apps") syncAppSelection(el("page-body"));
  }
  clipboardController.markRendered();
  refreshChartInspection();
  if (activityPosition) {
    const scroll = el("page-body").querySelector<HTMLElement>(".activity-scroll");
    if (scroll) {
      if (scroll.scrollLeft !== activityPosition[0]!) scroll.scrollLeft = activityPosition[0]!;
      if (scroll.scrollTop !== activityPosition[1]!) scroll.scrollTop = activityPosition[1]!;
    }
  }
  const bodyBusy = String(state.busy);
  if (el("page-body").getAttribute("aria-busy") !== bodyBusy) el("page-body").setAttribute("aria-busy", bodyBusy);
  if (focusKey && document.activeElement !== focused) for (const button of focusArea!.querySelectorAll<HTMLElement>("button, input")) {
    if (focusKeyOf(button) === focusKey) { button.focus({ preventScroll: true }); break; }
  }
  renderSidebarMetrics();
}
function setElText(id: string, value: string) {
  const node = el(id);
  if (node.textContent !== value) node.textContent = value;
}
function setElTitle(id: string, value: string) {
  const node = el(id);
  if (node.title !== value) node.title = value;
}
function renderSidebarMetrics() {
  const s = state.snapshot;
  if (!s) return;
  setElText("nav-cpu", s.cpu.ready ? percent(s.cpu.usage) : "—");
  setElText("nav-memory", !s.memory.error && s.memory.total > 0 ? percent(s.memory.used / s.memory.total * 100) : "—");
  setElText("nav-disk", s.disk.capacityError || !s.disk.volume.total ? "—" : formatCapacity(s.disk.volume.available));
  setElText("nav-gpu", s.gpu.available ? percent(s.gpu.usage) : "—");
  setElTitle("nav-gpu", s.gpu.available ? t("GPU 使用率") : s.gpu.error || t("不可用"));
  const networkReady = s.network.ready && !s.network.error;
  setElText("nav-network", networkReady ? `↓ ${formatRate(s.network.download)}` : "—");
  setElTitle("nav-network", networkReady ? t("下载") : s.network.error || (hasNetworkCounters(s.network) ? t("采样中") : t("不可用")));
  setElText("nav-sensors", s.sensors.dieTemperature == null ? "—" : `${s.sensors.dieTemperature.toFixed(1)}°`);
  setElTitle("nav-sensors", t("HID 芯片传感器最高读数，非 CPU 核心温度。"));
  const batteryAvailable = !s.battery.error && s.battery.present;
  setElText("nav-energy", batteryAvailable ? percent(s.battery.percent) : "—");
  setElTitle("nav-energy", batteryAvailable ? t("电池电量") : s.battery.error || t("未检测到内置电池"));
}
function renderNavigation(selected: Page) {
  for (const button of el("navigation").querySelectorAll<HTMLButtonElement>("button")) {
    if (button.dataset.page === selected) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
}
function renderSidebarTools() {
  const nav = el("navigation");
  const prefs = preferencesStore.get();
  const showUntilLoaded = !isMyGo() || !!prefs.preferencesError;
  for (const tool of ["calculator", "clipboard"] as const) {
    const button = nav.querySelector<HTMLButtonElement>(`[data-page="${tool}"]`);
    if (button) button.hidden = !(prefs.preferences ? prefs.draft.sidebarTools[tool] : showUntilLoaded);
  }
}
function recordProcessSample() {
  const process = selectedProcess(state);
  if (!process || !state.processes) return;
  const at = state.processes.updatedAt;
  const cutoff = Date.parse(at) - 60_000;
  const history = (state.processHistory || []).filter(point => trendTime(point) > cutoff);
  if (history.at(-1)?.at !== at) history.push({ at, cpu: process.cpuReady ? process.cpu : null, memory: process.memory, gpu: null, diskRead: null, diskWrite: null, download: null, upload: null, battery: null, power: null, cpuTemperature: null, gpuTemperature: null, ssdTemperature: null, batteryTemperature: null });
  state.processHistory = history;
}
async function loadProcesses(live = false, force = false) {
  if (!force && state.processes && !state.processError && state.processes.updatedAt === state.snapshot?.processUpdatedAt) return;
  try {
    const result = await readProcesses(force);
    if (live && state.paused) return;
    state.processes = result; state.processError = state.processes.error; recordProcessSample();
  }
  catch (reason) { if (!live || !state.paused) state.processError = String(reason); }
}
const refreshProcessView = singleFlight(async () => {
  await loadProcesses(true);
  if (!state.paused && !document.hidden && ["processes", "apps", "connections"].includes(state.page)) render();
});
const refreshConnectionView = singleFlight(async () => {
  await connections(true);
  if (state.page === "connections" && !state.paused && !document.hidden) render();
});
const snapshotCoordinator = createSnapshotCoordinator({
  getPage: () => state.page,
  getSnapshot: () => state.snapshot,
  setSnapshot: snapshot => { state.snapshot = snapshot; },
  getHistory: () => state.history,
  setHistory: history => { state.history = history; },
  clearProcessHistory: () => { state.processHistory = []; },
  getHistorySeconds: () => state.info?.historySeconds ?? null,
  isPaused: () => state.paused,
  isStopped: () => stopped,
  isHidden: () => document.hidden,
  fetchHistory: () => System.history(),
  fetchHistorySince: at => System.historySince(at),
  onClearDataError: () => { if (errorKind === "data") error(""); },
  onRenderFull: () => { render(); },
  onRenderLight: snapshot => {
    renderSidebarMetrics();
    if (state.page === "apps" || state.page === "cleanup") {
      const subtitle = `${!el("connection-error").hidden && errorKind === "data" ? t("更新中断 · 上次数据") : state.paused ? t("视图已暂停") : t("本机实时数据")} · ${timeLabel(snapshot.updatedAt)}`;
      if (el("page-subtitle").textContent !== subtitle) el("page-subtitle").textContent = subtitle;
    }
  },
  onAfterSnapshot: ({ hadBattery }) => {
    if (["processes", "apps", "connections"].includes(state.page)) void refreshProcessView();
    if (state.page === "connections") void refreshConnectionView();
    if (state.page === "devices") void devicesController.load();
    if (state.page === "energy" || (!hadBattery && needsBatteryCare())) void loadBatteryCare();
    if (state.page === "launcher" && preferencesStore.get().launcher?.indexing) void preferencesStore.loadLauncher();
    if (state.page === "settings" && preferencesStore.get().preferences) void preferencesStore.refreshTrayPreview();
  },
  onHistoryError: reason => {
    error(`${t("读取历史失败：")}${String(reason)}${t("。当前显示上次成功的数据。")}`);
    render();
  },
});
function readHistory(snapshot: Snapshot, live: boolean) {
  return snapshotCoordinator.readHistory(snapshot, live);
}
function receive(snapshot: Snapshot) {
  return snapshotCoordinator.receive(snapshot);
}
async function initialize() {
  const result = await System.initialize();
  void System.setActivePage(state.page);
  state.info = result.info;
  if (!state.snapshot || result.snapshot.sequence >= state.snapshot.sequence) {
    if (state.snapshot?.historyGeneration !== result.snapshot.historyGeneration) state.processHistory = [];
    state.snapshot = result.snapshot;
    state.history = mergeHistory([], result.history, Date.parse(result.snapshot.updatedAt), result.info.historySeconds);
  }
  el("machine-name").textContent = t("本机");
  el("machine-name").title = result.info.machine.hostname;
  el("machine-detail").textContent = result.info.machine.chip || result.info.machine.architecture;
  loadSettingsBattery();
}
function needsBatteryCare() {
  return state.page === "energy" || (state.page === "settings" && !!preferencesStore.get().preferences?.chargeManagement);
}
const loadBatteryCare = singleFlight(async () => {
  if (state.info?.machine.platform !== "darwin" || !state.snapshot?.battery.present) return;
  const old = state.care;
  const previousError = state.careReadError;
  try {
    receiveChargePolicy(state, await Battery.batteryCare());
  } catch (reason) {
    receiveChargePolicy(state, undefined, String(reason));
  }
  if (needsBatteryCare() && (previousError !== state.careReadError || JSON.stringify(old) !== JSON.stringify(state.care))) render();
});
async function openChargeSettings(initialRefresh?: Promise<void>) {
  const alreadyOpen = state.page === "energy" && !navigationTarget;
  // Reserve the navigation now so a later menu action can supersede it.
  await Promise.all([navigate("energy"), initialRefresh]);
  if (state.page !== "energy" || navigationTarget || stopped) return;
  await loadBatteryCare(alreadyOpen);
  // The navigation and battery renders are batched into the next frame.
  requestAnimationFrame(() => {
    if (state.page !== "energy" || navigationTarget) return;
    const target = document.getElementById("charge-management");
    const card = target?.closest(".hw-card");
    card?.scrollIntoView({ block: card.clientHeight > el("content-scroll").clientHeight ? "start" : "nearest" });
    target?.focus({ preventScroll: true });
  });
}

async function openFullDiskAccessSettings() {
  try { await System.openFullDiskAccessSettings(); if (errorKind === "action") error("", "action"); }
  catch (reason) { error(t("无法打开系统设置：{{error}}", { error: String(reason) }), "action"); }
}
async function connections(live = false, force = false) {
  if (!force && state.connections && !state.connectionError && performance.now() - connectionTime < state.info!.processRefreshSeconds * 1000) return;
  connectionTime = performance.now();
  try {
    const result = await readConnections(force);
    if (live && state.paused && state.page === "connections") return;
    state.connections = result; state.connectionError = "";
    connectionTime = performance.now();
  } catch (reason) {
    if (!live || !state.paused || state.page !== "connections") state.connectionError = String(reason);
  }
}
function preloadInspection() {
  if (inspectionPreloadScheduled || !state.info || !isMyGo()) return;
  inspectionPreloadScheduled = true;
  const preload = () => {
    if (stopped) return;
    // Keep cached process inspection warm; connections load on demand when the page opens.
    void loadProcesses(true).then(() => {
      if (!state.paused && ["processes", "apps", "connections"].includes(state.page)) render();
    });
  };
  if (typeof window.requestIdleCallback === "function") window.requestIdleCallback(preload);
  else requestAnimationFrame(() => { setTimeout(preload, 0); });
}
let reinitializeAfterRefresh = false;
async function refresh(reinitialize = false) {
  if (state.busy) {
    reinitializeAfterRefresh ||= reinitialize;
    return;
  }
  if (!isMyGo()) { error(t("实时数据仅在 RockshinOps 桌面应用中可用。请运行 bun run dev 启动应用。")); return; }
  const live = !state.paused;
  reactPageError = "";
  state.busy = true; error(""); render();
  try {
    if (reinitialize || !state.info) await initialize();
    else {
      const snapshot = await System.refresh();
      await readHistory(snapshot, live);
      if (live && state.paused) return;
    }
    if (["processes", "apps", "connections"].includes(state.page)) await loadProcesses(live, true);
    if (state.page === "connections") await connections(live, true);
    if (state.page === "devices") await devicesController.load(true);
  } catch (reason) {
    if (!live || !state.paused) error(`${t("连接采集服务失败：")}${String(reason)}${t("。可再次点击刷新重试。")}`);
  } finally {
    state.busy = false;
    render();
    if (reinitializeAfterRefresh) {
      reinitializeAfterRefresh = false;
      void refresh(true);
    } else preloadInspection();
  }
}
const updateCalculatorInputSource = calculatorInputTransitions(active => Calculator.setCalculatorInputActive(active), reason => {
  console.error(reason);
  error(`${t("无法切换计算器输入法：")}${String(reason)}`);
});

async function navigate(page: Page, target?: ViewState["processTarget"]) {
  const query = target ? ("app" in target ? target.app : String(target.pid)) : "";
  const current = navigationTarget || state;
  if (page === current.page && query === current.query) return;
  const epoch = ++navigationEpoch;
  navigationTarget = { page, query };
  renderNavigation(page);
  // Paint the selected item before constructing a potentially large table.
  await new Promise<void>(resolve => requestAnimationFrame(() => { setTimeout(resolve, 0); }));
  if (epoch !== navigationEpoch) return;
  const inputTransition = isMyGo() ? updateCalculatorInputSource(page === "calculator") : undefined;
  if (inputTransition) {
    await inputTransition;
    if (epoch !== navigationEpoch) return;
  }
  navigationTarget = null;
  if (state.page === "energy" && page !== "energy") {
    state.chargeDraft = undefined;
    state.applyWhenIdle = false;
    state.chargeError = "";
  }
  pageControllers.get(state.page)?.leave?.();
  state.page = page; state.query = query; state.selectedProcess = null;
  if (isMyGo()) void System.setActivePage(page);
  state.processTarget = target;
  if (target) { state.processScope = "all"; state.onlyMine = false; state.processHistory = []; }
  if (state.paused && !metricPages.includes(page)) {
    state.paused = false;
    snapshotCoordinator.flushIfReady();
  }
  if (page === "apps" && !["cpu", "memory", "name"].includes(state.sort)) state.sort = "cpu";
  el("content-scroll").scrollTop = 0; render(true);
  if (page === "energy") {
    if (!preferencesStore.get().preferences) void preferencesStore.load();
    void loadBatteryCare();
  }
  if (page === "settings") {
    if (!preferencesStore.get().preferences) void preferencesStore.load();
    else void preferencesStore.refreshTrayPreview();
    await loadSettingsStatus();
  }
  if (page === "launcher" && isMyGo()) await preferencesStore.loadLauncher();
  if (page === "clipboard") await clipboardController.enter?.(epoch);
  if (!isMyGo() || !state.info) return;
  if (page === "devices") await devicesController.enter?.(epoch);
  if (page === "connections") {
    await Promise.all([loadProcesses(), connections(true), state.portsLoaded ? Promise.resolve() : portsController.loadFavorites()]);
    if (epoch === navigationEpoch) render();
  } else if (["processes", "apps"].includes(page)) {
    await loadProcesses();
    if (epoch !== navigationEpoch) return;
    render();
  }
}
async function inspectPortProcess(pid: number, identity: string) {
  await navigate("processes", { pid, identity });
  if (state.page !== "processes" || state.query !== String(pid)) return;
  state.selectedProcess = { pid, identity }; recordProcessSample(); render();
}
function loadSettingsBattery() {
  if (state.page === "settings" && state.snapshot?.battery.present && state.prefs?.preferences?.chargeManagement) void loadBatteryCare();
}
function loadSettingsStatus() {
  loadSettingsBattery();
  return preferencesStore.loadStatus();
}
document.addEventListener("input", event => {
  pageControllers.get(state.page)?.onInput?.(event.target as HTMLInputElement);
});
document.addEventListener("change", event => {
  pageControllers.get(state.page)?.onChange?.(event.target as HTMLInputElement);
});
async function terminateSelectedProcess(force: boolean) {
  if (state.processAction?.busy) return;
  const process = selectedProcess(state);
  if (!process || !canQuit(process)) return;
  const prompt = force
    ? t("强制退出 {{name}}（PID {{pid}}）？未保存的数据可能丢失。", { name: process.name, pid: process.pid })
    : t("请求退出 {{name}}（PID {{pid}}）？进程可能拒绝或延迟退出。", { name: process.name, pid: process.pid });
  if (!window.confirm(prompt)) return;
  const action = { pid: process.pid, identity: process.identity, busy: true, error: false, message: t("正在发送退出请求…") };
  state.processAction = action; render();
  try {
    await System.terminateProcess(process.pid, process.identity, force);
    action.message = force ? t("强制退出请求已发送，等待进程列表更新。") : t("退出请求已发送；若进程仍在运行，可稍后强制退出。");
    try { await System.refresh(); await loadProcesses(false, true); }
    catch (reason) { action.message += ` ${t("刷新进程列表失败：")}${String(reason)}`; }
  } catch (reason) {
    action.error = true; action.message = `${t("退出失败：")}${String(reason)}`;
  } finally { action.busy = false; render(); }
}
async function hide() {
  try { await System.hideWindow(); }
  catch (reason) { error(`${t("无法收起窗口：")}${String(reason)}`, "action"); }
}
document.addEventListener("click", event => {
  const processRow = (event.target as Element).closest<HTMLElement>("[data-select-process]");
  if (processRow) {
    const pid = Number(processRow.dataset.selectProcess);
    const identity = processRow.closest("tr")?.dataset.identity;
    if (identity === undefined) return;
    const selection = { pid, identity };
    if (!matchesSelection(state, selection)) state.processHistory = [];
    state.selectedProcess = selection; recordProcessSample(); render(); return;
  }
  const button = (event.target as Element).closest<HTMLButtonElement>("button");
  if (!button || button.disabled) return;
  if (button.hasAttribute("data-display-keys")) {
    void preferencesStore.toggleDisplayKeys();
    return;
  }
  if (pageControllers.get(state.page)?.onClick?.(button)) return;
  if (button.dataset.action === "toggle-charge-management") {
    const prefs = preferencesStore.get();
    if (!prefs.preferences || state.chargeBusy || prefs.preferencesBusy) return;
    state.chargeDraft = undefined;
    state.chargeError = "";
    render();
    void preferencesStore.toggleChargeManagement(state.chargeBusy);
    return;
  }
  if (button.dataset.energyThreshold != null) {
    void preferencesStore.setEnergyThreshold(Number(button.dataset.energyThreshold));
    return;
  }
  if (button.dataset.page) { void navigate(button.dataset.page as Page); return; }
  if (button.dataset.app) { void navigate("processes", { app: button.dataset.app }); return; }
  if (button.dataset.process) { void navigate("processes", { pid: Number(button.dataset.process), identity: button.dataset.identity || "" }); return; }
  if (button.dataset.processScope) { state.processScope = button.dataset.processScope as ViewState["processScope"]; state.onlyMine = false; renderListFromTop(true); return; }
  if (button.dataset.processSort) { const key = button.dataset.processSort as NonNullable<ViewState["processOrder"]>["key"]; state.processOrder = { key, descending: state.processOrder?.key === key ? !state.processOrder.descending : key !== "name" }; renderListFromTop(); return; }
  if (button.dataset.connectionSort) { state.connectionSort = nextConnectionSort(state.connectionSort, button.dataset.connectionSort as ConnectionSortKey); renderListFromTop(); return; }
  if (button.dataset.range) { state.range = Number(button.dataset.range); render(); return; }
  switch (button.dataset.action) {
    case "quit-process": void terminateSelectedProcess(false); break;
    case "force-quit-process": void terminateSelectedProcess(true); break;
    case "close-process": state.selectedProcess = null; render(); break;
    case "pause":
      state.paused = !state.paused;
      render();
      if (!state.paused) {
        snapshotCoordinator.flushIfReady();
        void refresh();
      }
      break;
    case "refresh": void refresh(); break;
    case "open-full-disk-access": void openFullDiskAccessSettings(); break;
    case "hide": void hide(); break;
  }
});
el("page-filters").addEventListener("input", event => {
  const input = event.target as HTMLInputElement;
  if (input.id === "search") {
    state.query = input.value;
    state.processTarget = undefined;
    if (!pageControllers.get(state.page)?.onSearch?.(input.value)) renderListFromTop();
  }
});
el("page-filters").addEventListener("change", event => {
  const input = event.target as HTMLInputElement;
  if (input.id === "only-mine") {
    state.onlyMine = input.checked;
    renderListFromTop();
  }
});
installDropdown("sort", value => { state.sort = value; renderListFromTop(true); });
el("page-body").addEventListener("scroll", event => {
  const scroll = event.target as HTMLElement;
  if (!scroll.classList.contains("activity-scroll")) return;
  const next = tableWindow(scroll.scrollTop, scroll.clientHeight);
  if (next.start !== state.tableWindow?.start || next.count !== state.tableWindow?.count) render();
}, { capture: true, passive: true });
new ResizeObserver(() => {
  if (state.page === "processes" || state.page === "connections") render();
}).observe(el("page-body"));
document.addEventListener("keydown", event => {
  if (pageControllers.get(state.page)?.onKeyDown?.(event)) return;
  if ((event.metaKey || event.ctrlKey) && event.key === ",") { event.preventDefault(); void navigate("settings"); }
});
const refreshChartInspection = bindChartInspection(el("page-body"), state);
bindAppUninstall(el("page-body"), filters => {
  if (state.page === "apps") render(filters);
});
bindChargeControls(el("page-body"), state, () => { if (state.page === "energy" || state.page === "settings") render(); }, loadBatteryCare);
document.querySelector(".sidebar")!.setAttribute("aria-label", t("RockshinOps 导航"));
el("navigation").setAttribute("aria-label", t("监控页面"));
el("machine-detail").textContent = t("正在连接本机…");
render(true);
function applyLocalizedChrome(language: string) {
  document.documentElement.lang = language;
  el("navigation").innerHTML = navigation(hasClipboardHistory);
  renderSidebarTools();
  renderNavigation(navigationTarget?.page ?? state.page);
  el("machine-name").textContent = t("本机");
  if (!state.info) el("machine-detail").textContent = t("正在连接本机…");
  document.querySelector(".sidebar")!.setAttribute("aria-label", t("RockshinOps 导航"));
  el("navigation").setAttribute("aria-label", t("监控页面"));
}
if (!initialLanguage.startsWith("zh")) {
  void ensureLanguage(initialLanguage).then(current => {
    if (!current) return;
    applyLocalizedChrome(i18n.language);
    render(true);
  });
}
if (isMyGo()) {
  // A WebView reload starts on Overview even if the native window was in Calculator.
  void updateCalculatorInputSource(false);
  const offLocale = onLocaleChange(language => {
    void ensureLanguage(language).then(current => {
      if (!current) return;
      applyLocalizedChrome(language);
      state.processes = null; state.connections = null;
      inspectionPreloadScheduled = false;
      state.processError = ""; state.connectionError = "";
      error(""); render(true); void refresh(true);
    });
  });
  document.addEventListener("visibilitychange", () => {
    pageControllers.get(state.page)?.onVisibilityChange?.(document.hidden);
    if (!document.hidden) snapshotCoordinator.flushIfReady();
    if (!document.hidden && state.page === "settings") void loadSettingsStatus();
    if (!document.hidden && state.page === "launcher") void preferencesStore.loadLauncher();
  });
  window.addEventListener("focus", () => {
    pageControllers.get(state.page)?.onFocus?.();
    if (state.page === "settings") void loadSettingsStatus();
    if (state.page === "launcher") void preferencesStore.loadLauncher();
  });
  const off = events.metricsChanged.on(snapshot => { void receive(snapshot); });
  const offAlerts = events.alertErrorChanged.on(status => {
    preferencesStore.setAlertError(status);
  });
  const offSettings = events.settingsOpened.on(() => { void navigate("settings"); });
  // Initialize can flush a queued menu action before the first snapshot returns.
  const initialRefresh = Promise.resolve().then(() => refresh());
  const offChargePolicy = events.chargePolicyChanged.on(() => {
    const p = preferencesStore.get();
    if (needsBatteryCare() && !state.chargeBusy && !state.paused && p.draft.chargeManagement === p.preferences?.chargeManagement) void loadBatteryCare(true);
  });
  const offChargeSettings = events.chargeSettingsOpened.on(() => { void openChargeSettings(initialRefresh); });
  const offMenuBarSettings = events.menuBarSettingsOpened.on(() => { void navigate("menubar"); });
  const offClipboard = events.clipboardHistoryChanged.on(() => { void clipboardController.load(); });
  const offCalculator = events.calculatorOpened.on(expression => {
    calculatorDraft.imports.push({ expression });
    if (state.page === "calculator" && !navigationTarget) render();
    else void navigate("calculator");
  });
  window.addEventListener("pagehide", () => { stopped = true; off(); offAlerts(); offSettings(); offChargePolicy(); offChargeSettings(); offMenuBarSettings(); offClipboard(); offCalculator(); offLocale(); }, { once: true });
  void preferencesStore.load();
} else {
  el("machine-detail").textContent = t("浏览器预览");
  error(t("实时数据仅在 RockshinOps 桌面应用中可用。请运行 bun run dev 启动应用。"));
}
