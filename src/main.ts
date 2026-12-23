import { t, i18n, ensureLanguage, resolveLanguage, type Language } from "./i18n";
import { appUninstallStatus, bindAppUninstall, syncAppSelection } from "./app-uninstall";
import { calculatorInputTransitions } from "./calculator-navigation";
import { isMyGo, locale, onLocaleChange } from "mygo-runtime";
import { System, events, type DeviceState, type LauncherSearch, type Preferences, type Snapshot, type Trend } from "./mygo";
import { formatBytes, formatCapacity, formatMemory, formatRate, percent, timeLabel } from "./format";
import { icon } from "./icons";
import { bindChargeControls, receiveChargePolicy, syncChargeInputs } from "./charge-controller";
import { bindChartInspection } from "./chart-inspection";
import { mergeHistory } from "./history";
import { updateLiveContent } from "./live-content";
import { PageContent } from "./page-content";
import { tableWindow } from "./table-window";
import { singleFlight } from "./single-flight";
import { appEnergy, defaultBatteryIcon } from "../rockshinops.json";
import { installDropdown } from "./dropdown";
import { nextConnectionSort, type ConnectionSortKey } from "./connections";
import { listeningPorts, portActionKey } from "./ports";
import { alertKinds, menuBarChoices, preferencesDirty, restoreFailedPreferences } from "./settings";
import type { CalculatorDraft } from "./react-pages";
import { clipboardIntent, pasteError } from "./clipboard-ui";
import { showClipboardPreview, showClipboardSnippetDialog } from "./clipboard-view";
import { actionControls, canQuit, matchesSelection, selectedProcess, connectionSubtitle, processSubtitle, filterControls, hasNetworkCounters, metricPages, navigation, pages, renderBody, type Page, type ViewState } from "./views";

const el = (id: string) => document.getElementById(id)!;
const hasClipboardHistory = isMyGo() && navigator.userAgent.includes("Mac");
const state: ViewState = {
  page: "overview", info: null, snapshot: null, history: [], range: 60, paused: false,
  processes: null, connections: null, connectionSort: null, connectionMode: "all", portScope: "all", favoritePorts: [], portsLoaded: false, selectedProcess: null, processOrder: { key: "cpu", descending: true }, query: "", sort: "cpu", onlyMine: false,
  busy: false, processError: "", connectionError: "",
  devices: null, deviceBusy: "", deviceError: "", deviceNetworks: null, deviceVolumeDraft: null,
  startup: null, startupBusy: false, startupError: "",
  launcher: null, launcherBusy: false, launcherError: "",
  energyThresholdDraft: appEnergy.defaultLevel, chargeManagementDraft: false,
  preferences: null, displayKeysDraft: false, updateProxyDraft: false, menuBarDraft: [], batteryIconDraft: defaultBatteryIcon, trayPreview: null, languageDraft: "system", preferencesBusy: false, preferencesError: "",
  sidebarToolsDraft: { calculator: false, clipboard: false },
  alertDraft: { cpu: false, disk: false, power: false, batteryHeat: false, charged: false }, alertError: "",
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
let updating = false;
let queuedSnapshot: Snapshot | null = null;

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
  const focusKey = focusArea ? focused?.dataset.focusKey || focused?.dataset.action || focused?.dataset.range || focused?.dataset.page || focused?.dataset.app || focused?.dataset.appFile || focused?.dataset.appSelectAll || focused?.dataset.process || focused?.dataset.selectProcess || focused?.dataset.metric || focused?.dataset.connectionSort || focused?.dataset.processSort || focused?.dataset.processScope || focused?.dataset.connectionMode || focused?.dataset.favoritePort || focused?.dataset.copyPort || focused?.dataset.portProcess || focused?.dataset.closePort || focused?.dataset.portScope || focused?.dataset.portQuery || focused?.dataset.clipboardId : undefined;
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
      reactPages.renderReactPage(el("page-body"), state, (language: Language) => { state.languageDraft = language; render(); void saveSettings(); }, () => void openFullDiskAccessSettings(), shortcut => { if (state.launcher) void setLauncher(state.launcher.enabled, state.launcher.files, shortcut); }, appearance => { void setLauncherAppearance(appearance); }, calculatorDraft, hasClipboardHistory);
    } else {
      el("page-body").textContent = reactPageError ? `${t("页面加载失败，请重试。")} ${reactPageError}` : t("正在加载页面…");
      void loadReactPages();
    }
  } else {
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
    if (state.page === "devices") {
      for (const key of displayDrafts.keys()) {
        if (!document.getElementById(key)) displayDrafts.delete(key);
      }
      for (const slider of document.querySelectorAll<HTMLInputElement>("[data-display-control]")) {
        if (!displayDrafts.has(slider.id)) {
          slider.value = slider.defaultValue;
          showDisplayDraft(slider);
        }
      }
    }
    if (state.page === "devices" && state.deviceVolumeDraft == null) {
      const slider = document.getElementById("device-volume") as HTMLInputElement | null;
      if (slider) slider.value = String(Math.round(state.devices?.audio.volume ?? 0));
    }
    renderedPage = state.page;
    renderedAboutLanguage = state.page === "about" ? i18n.language : "";
    renderedAboutInfo = state.page === "about" ? state.info : null;
    renderedBody = body;
    if (state.page === "apps") syncAppSelection(el("page-body"));
  }
  displayedClipboard = state.page === "clipboard" ? state.clipboardHistory : null;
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
    if ([button.dataset.focusKey, button.dataset.action, button.dataset.range, button.dataset.page, button.dataset.app, button.dataset.appFile, button.dataset.appSelectAll, button.dataset.process, button.dataset.selectProcess, button.dataset.metric, button.dataset.connectionSort, button.dataset.processSort, button.dataset.processScope, button.dataset.connectionMode, button.dataset.favoritePort, button.dataset.copyPort, button.dataset.portProcess, button.dataset.closePort, button.dataset.portScope, button.dataset.portQuery, button.dataset.clipboardId].includes(focusKey)) { button.focus({ preventScroll: true }); break; }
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
  const showUntilLoaded = !isMyGo() || !!state.preferencesError;
  for (const tool of ["calculator", "clipboard"] as const) {
    const button = nav.querySelector<HTMLButtonElement>(`[data-page="${tool}"]`);
    if (button) button.hidden = !(state.preferences ? state.sidebarToolsDraft[tool] : showUntilLoaded);
  }
}
function recordProcessSample() {
  const process = selectedProcess(state);
  if (!process || !state.processes) return;
  const at = state.processes.updatedAt;
  const history = (state.processHistory || []).filter(point => Date.parse(point.at) > Date.parse(at) - 60_000);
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
function queueSnapshot(snapshot: Snapshot) {
  if (!queuedSnapshot || snapshot.sequence >= queuedSnapshot.sequence) queuedSnapshot = snapshot;
}
async function readHistory(snapshot: Snapshot, live: boolean) {
  const historySeconds = state.info!.historySeconds;
  const sameGeneration = state.snapshot?.historyGeneration === snapshot.historyGeneration;
  let incoming: Trend[];
  if (sameGeneration && state.snapshot && snapshot.sequence === state.snapshot.sequence + 1 && snapshot.latestTrend) {
    incoming = [snapshot.latestTrend];
  } else {
    const last = sameGeneration ? state.history.at(-1) : undefined;
    incoming = last ? await System.historySince(last.at) : await System.history();
    if (live && state.paused) return queueSnapshot(snapshot);
  }
  if (!state.snapshot || snapshot.sequence >= state.snapshot.sequence) {
    if (!sameGeneration) {
      state.history = [];
      state.processHistory = [];
    }
    state.snapshot = snapshot;
    state.history = mergeHistory(state.history, incoming, Date.parse(snapshot.updatedAt), historySeconds);
  }
}
async function receive(snapshot: Snapshot) {
  if (stopped || !state.info) return;
  if (state.snapshot && snapshot.sequence < state.snapshot.sequence) return;
  if (updating || state.paused || document.hidden) {
    return queueSnapshot(snapshot);
  }
  updating = true;
  queuedSnapshot = null;
  const epoch = navigationEpoch;
  const hadSnapshot = !!state.snapshot;
  const prevDisk = state.snapshot?.disk;
  const hadBattery = state.snapshot?.battery.present;
  try {
    await readHistory(snapshot, true);
    if (state.paused || stopped) return;
    if (document.hidden) return queueSnapshot(snapshot);
    if (errorKind === "data") error("");
    if (epoch === navigationEpoch) {
      const cleanupDiskChanged = state.page === "cleanup" && (
        !prevDisk
        || prevDisk.capacityError !== snapshot.disk.capacityError
        || prevDisk.volume.available !== snapshot.disk.volume.available
        || prevDisk.volume.total !== snapshot.disk.volume.total
      );
      if (!hadSnapshot || metricPages.includes(state.page) || state.page === "about" || cleanupDiskChanged ||
        (state.page === "settings" && hadBattery !== snapshot.battery.present)) {
        render();
      } else {
        renderSidebarMetrics();
        if (state.page === "apps" || state.page === "cleanup") {
          const subtitle = `${!el("connection-error").hidden && errorKind === "data" ? t("更新中断 · 上次数据") : state.paused ? t("视图已暂停") : t("本机实时数据")} · ${timeLabel(snapshot.updatedAt)}`;
          if (el("page-subtitle").textContent !== subtitle) el("page-subtitle").textContent = subtitle;
        }
      }
    }
    if (["processes", "apps", "connections"].includes(state.page)) void refreshProcessView();
    if (state.page === "connections") void refreshConnectionView();
    if (state.page === "devices") void loadDevices();
    if (state.page === "energy" || (!hadBattery && needsBatteryCare())) void loadBatteryCare();
    if (state.page === "launcher" && state.launcher?.indexing) void loadLauncherSettings();
    if (state.page === "settings" && state.preferences) void refreshTrayPreview();
  } catch (reason) {
    if (state.paused || stopped) return;
    error(`${t("读取历史失败：")}${String(reason)}${t("。当前显示上次成功的数据。")}`);
    render();
  } finally {
    updating = false;
    if (queuedSnapshot && !state.paused && !document.hidden && !stopped) void receive(queuedSnapshot);
  }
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
}
function needsBatteryCare() {
  return state.page === "energy" || (state.page === "settings" && state.preferences?.chargeManagement);
}
const loadBatteryCare = singleFlight(async () => {
  if (state.info?.machine.platform !== "darwin" || !state.snapshot?.battery.present) return;
  const old = state.care;
  const previousError = state.careReadError;
  try {
    receiveChargePolicy(state, await System.batteryCare());
  } catch (reason) {
    receiveChargePolicy(state, undefined, String(reason));
  }
  if (needsBatteryCare() && (previousError !== state.careReadError || JSON.stringify(old) !== JSON.stringify(state.care))) render();
});
async function openChargeSettings() {
  const alreadyOpen = state.page === "energy" && !navigationTarget;
  await navigate("energy");
  if (state.page !== "energy") return;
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
    if (state.page === "devices") await loadDevices(true);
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
const updateCalculatorInputSource = calculatorInputTransitions(active => System.setCalculatorInputActive(active), reason => {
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
  if (state.page === "clipboard") clearClipboardView();
  if (state.page === "devices") {
    if (!writingDisplay) displayDrafts.clear();
    state.deviceVolumeDraft = null;
    state.deviceVolumeTarget = null;
  }
  state.page = page; state.query = query; state.selectedProcess = null;
  if (isMyGo()) void System.setActivePage(page);
  state.processTarget = target;
  if (target) { state.processScope = "all"; state.onlyMine = false; state.processHistory = []; }
  if (state.paused && !metricPages.includes(page)) {
    state.paused = false;
    if (queuedSnapshot) void receive(queuedSnapshot);
  }
  if (page === "apps" && !["cpu", "memory", "name"].includes(state.sort)) state.sort = "cpu";
  el("content-scroll").scrollTop = 0; render(true);
  if (page === "energy") {
    if (!state.preferences) void loadSettings();
    void loadBatteryCare();
  }
  if (page === "settings") {
    if (!state.preferences) await loadSettings();
    await loadSettingsStatus();
  }
  if (page === "launcher") await loadLauncherSettings();
  if (page === "clipboard") {
    requestAnimationFrame(() => { if (epoch === navigationEpoch) el("search").focus({ preventScroll: true }); });
    clipboardSearch = loadClipboard();
    await clipboardSearch;
  }
  if (!isMyGo() || !state.info) return;
  if (page === "devices") await loadDevices();
  if (page === "connections") {
    await Promise.all([loadProcesses(), connections(true), state.portsLoaded ? Promise.resolve() : loadPortFavorites()]);
    if (epoch === navigationEpoch) render();
  } else if (["processes", "apps"].includes(page)) {
    await loadProcesses();
    if (epoch !== navigationEpoch) return;
    render();
  }
}
const readDeviceState = singleFlight(() => System.devices());
const refreshDeviceState = singleFlight(() => System.refreshDevices());
function applyDeviceState(next: DeviceState) {
  if (state.devices && next.sequence < state.devices.sequence) return;
  state.devices = next;
  if (state.deviceVolumeTarget && (state.deviceVolumeTarget !== next.audio.defaultId || !next.audio.volumeSettable || next.audio.volume == null)) {
    state.deviceVolumeDraft = null;
    state.deviceVolumeTarget = null;
    queuedVolume = null;
  }
  if (next.wifi.location !== "allowed" || !next.wifi.powered) {
    state.deviceNetworks = null;
    state.deviceScanAt = undefined;
    state.deviceScanError = "";
  }
}
let displayRequest = 0;
const displayWrites = new Map<string, { id: string; control: string; value: number }>();
const displayDrafts = new Map<string, number>();
state.displayDrafts = displayDrafts;
async function loadDisplays(force: boolean) {
  if (writingDisplay) return;
  const request = ++displayRequest;
  try {
    const displays = await System.displayControls(force);
    if (request !== displayRequest) return;
    state.displays = displays;
    state.displayReadFailed = false;
    if (force) state.displayError = "";
  } catch {
    if (request !== displayRequest) return;
    state.displays = undefined;
    state.displayReadFailed = true;
  }
  if (state.page === "devices") render();
}

function showDisplayDraft(slider: HTMLInputElement) {
  const label = `${slider.value}%`;
  const output = slider.parentElement!.querySelector("output")!;
  if (output.textContent !== label) output.textContent = label;
  slider.setAttribute("aria-valuetext", label);
}

let writingDisplay = false;
async function commitDisplay(slider: HTMLInputElement) {
  displayRequest++;
  displayWrites.set(slider.id, { id: slider.dataset.displayId!, control: slider.dataset.displayControl!, value: Number(slider.value) });
  if (writingDisplay) return;
  writingDisplay = true;
  state.displayError = "";
  while (displayWrites.size) {
    const [key, change] = displayWrites.entries().next().value!;
    displayWrites.delete(key);
    try {
      state.displays = await System.setDisplayLevel(change.id, change.control, change.value);
    } catch {
      state.displayError = t("调节失败，请检查显示器连接和 DDC/CI 设置后刷新。");
    }
    if (displayDrafts.get(key) === change.value && !displayWrites.has(key)) displayDrafts.delete(key);
  }
  writingDisplay = false;
  if (state.displayError) void loadDisplays(false);
  if (state.page === "devices") render();
}
let deviceReadRequest = 0;
async function loadDevices(force = false) {
  if (state.deviceBusy) return;
  const request = ++deviceReadRequest;
  try {
    const devices = force ? await refreshDeviceState() : await readDeviceState();
    if (request !== deviceReadRequest && (!state.devices || devices.sequence <= state.devices.sequence)) return;
    applyDeviceState(devices);
    if (state.devices?.supported) void loadDisplays(force);
    state.deviceReadError = "";
  }
  catch (reason) {
    if (request !== deviceReadRequest) return;
    state.deviceReadError = String(reason);
  }
  if (state.page === "devices") render();
}
let deviceVolumeRevision = 0;
let queuedVolume: { id: string; value: number; revision: number } | null = null;
async function deviceAction(action: string, id: string, value = 0, volumeRevision = deviceVolumeRevision) {
  if (state.deviceBusy) {
    if (action === "volume" && state.deviceBusy.startsWith("volume:")) queuedVolume = { id, value, revision: volumeRevision };
    return;
  }
  state.deviceBusy = `${action}:${id}`; state.deviceError = ""; state.deviceMessage = ""; render();
  try {
    if (action === "scan") {
      state.deviceScanError = "";
      const networks = await System.scanWiFi();
      const wifi = state.devices?.wifi;
      if (!wifi?.powered || wifi.location !== "allowed") return;
      state.deviceNetworks = networks;
      state.deviceScanAt = new Date().toISOString();
    } else {
      applyDeviceState(await System.deviceAction(action, id, value));
      if (action === "connect" || action === "disconnect") state.deviceMessage = t("请求已发送，连接状态以系统更新为准。");
    }
  } catch (reason) {
    if (action === "scan") state.deviceScanError = String(reason);
    else state.deviceError = String(reason);
  } finally {
    state.deviceBusy = "";
    const nextVolume = queuedVolume; queuedVolume = null;
    if (nextVolume) {
      void deviceAction("volume", nextVolume.id, nextVolume.value, nextVolume.revision);
    } else {
      if (volumeRevision === deviceVolumeRevision) {
        state.deviceVolumeDraft = null; state.deviceVolumeTarget = null;
      }
      render();
      if (action !== "scan") void loadDevices(action === "output");
    }
  }
}
async function openDeviceSettings(section: string) {
  try { await System.openDeviceSettings(section); }
  catch (reason) { state.deviceError = String(reason); render(); }
}
document.addEventListener("input", event => {
  const slider = event.target as HTMLInputElement;
  if (slider.dataset.displayControl) {
    displayRequest++;
    displayDrafts.set(slider.id, Number(slider.value));
    showDisplayDraft(slider);
    return;
  }
  if (!slider.hasAttribute("data-device-volume")) return;
  deviceVolumeRevision++;
  state.deviceVolumeTarget ??= slider.dataset.deviceVolume!;
  state.deviceVolumeDraft = Number(slider.value);
  const value = `${slider.value}%`;
  el("device-volume-value").textContent = value;
  slider.setAttribute("aria-valuetext", value);
});
document.addEventListener("change", event => {
  const slider = event.target as HTMLInputElement;
  if (slider.dataset.displayControl) void commitDisplay(slider);
  if (slider.hasAttribute("data-device-volume")) void deviceAction("volume", slider.dataset.deviceVolume!, Number(slider.value));
});
async function loadPortFavorites() {
  state.portsError = "";
  try { state.favoritePorts = await System.favoritePorts(); state.portsLoaded = true; }
  catch (reason) { state.portsLoaded = false; state.portsError = `${t("读取端口收藏失败：")}${String(reason)}`; }
  render();
}
async function toggleFavoritePort(port: number) {
  if (state.portsSaving || !state.portsLoaded) return;
  state.portsSaving = true; state.portsError = ""; render();
  const favorites = state.favoritePorts || [];
  try { state.favoritePorts = await System.saveFavoritePorts(favorites.includes(port) ? favorites.filter(value => value !== port) : [...favorites, port]); }
  catch (reason) { state.portsError = `${t("保存端口收藏失败：")}${String(reason)}`; }
  finally { state.portsSaving = false; render(); }
}
async function copyPortAddress(address: string) {
  try { await System.copyPortAddress(address); state.portMessage = { text: t("已复制 {{address}}", { address }), error: false }; }
  catch (reason) { state.portMessage = { text: `${t("复制失败：")}${String(reason)}`, error: true }; }
  render();
}
async function inspectPortProcess(pid: number, identity: string) {
  await navigate("processes", { pid, identity });
  if (state.page !== "processes" || state.query !== String(pid)) return;
  state.selectedProcess = { pid, identity }; recordProcessSample(); render();
}
async function closePortProcess(key: string) {
  if (state.portAction?.busy) return;
  const rows = listeningPorts(state.connections?.items || [], state.processes?.items || []);
  const row = rows.find(item => portActionKey(item) === key && item.pid > 1 && item.identity && item.process);
  if (!row) { state.portMessage = { text: t("进程信息不可用，无法结束。"), error: true }; render(); return; }
  const prompt = t("强制退出 {{name}}（PID {{pid}}）以关闭端口 {{port}}？未保存的数据可能丢失。", { name: row.process, pid: row.pid, port: row.port });
  if (!window.confirm(prompt)) return;
  state.portAction = { key, busy: true }; render();
  try {
    await System.terminatePortProcess(row.pid, row.identity, row.port);
    state.portMessage = { text: t("已向 {{name}} 发送强制退出请求，等待端口 {{port}} 更新。", { name: row.process, port: row.port }), error: false };
    try { await System.refresh(); await loadProcesses(false, true); await connections(false, true); }
    catch (reason) { state.portMessage = { text: `${state.portMessage.text} ${t("刷新失败：")}${String(reason)}`, error: true }; }
  } catch (reason) {
    state.portMessage = { text: `${t("关闭端口失败：")}${String(reason)}`, error: true };
  } finally { state.portAction = undefined; render(); }
}
const loadSettings = singleFlight(async () => {
  try {
    state.preferences = await System.preferences();
    resetSettingsDrafts(state.preferences); state.preferencesError = "";
  } catch (reason) { state.preferencesError = `${t("无法读取设置：")}${String(reason)}`; }
  renderSidebarTools();
  if (state.page === "devices" || state.page === "energy") render();
  if (state.page === "settings") { render(); void refreshTrayPreview(); }
});
let alertRequest = 0;
async function loadAlertError() {
  const request = ++alertRequest;
  const status = await System.alertError().catch(() => "unavailable");
  if (request !== alertRequest) return;
  state.alertError = status;
  if (state.page === "settings") render();
}
function loadSettingsStatus() {
  if (needsBatteryCare()) void loadBatteryCare();
  return Promise.all([loadAlertError(), loadStartupSettings()]);
}
let startupRequest = 0;
async function loadStartupSettings() {
  if (state.startupBusy) return;
  const request = ++startupRequest;
  try {
    const startup = await System.startupSettings();
    if (request !== startupRequest) return;
    state.startup = startup; state.startupError = "";
  } catch (reason) {
    if (request !== startupRequest) return;
    state.startup = null;
    state.startupError = `${t("无法读取设置：")}${String(reason)}`;
  }
  if (state.page === "settings") render();
}
let launcherRequest = 0;
async function loadLauncherSettings() {
  if (state.launcherBusy || !isMyGo()) return;
  const request = ++launcherRequest;
  try {
    const launcher = await System.launcherSettings();
    if (request !== launcherRequest) return;
    state.launcher = launcher; state.launcherError = "";
  } catch (reason) {
    if (request !== launcherRequest) return;
    state.launcherError = `${t("无法读取设置：")}${String(reason)}`;
  }
  if (state.page === "launcher") render();
}
let clipboardRequest = 0;
let clipboardSearch = Promise.resolve();
let displayedClipboard: LauncherSearch | null | undefined;
let clipboardCopyFeedbackTimer: number | undefined;
function setClipboardCopyFeedback(id?: string) {
  window.clearTimeout(clipboardCopyFeedbackTimer);
  state.clipboardCopiedId = id;
  clipboardCopyFeedbackTimer = id ? window.setTimeout(() => {
    setClipboardCopyFeedback();
    render();
  }, 1000) : undefined;
}
function clearClipboardView() {
  clipboardRequest++;
  state.clipboardHistory = null;
  state.clipboardReadError = false;
  state.clipboardError = undefined;
  setClipboardCopyFeedback();
  document.querySelector<HTMLDialogElement>(".clipboard-preview-dialog[open], .clipboard-snippet-dialog[open]")?.close();
}
async function loadClipboard() {
  if (state.page !== "clipboard" || document.hidden || state.clipboardBusy) return;
  const request = ++clipboardRequest;
  try {
    const history = await System.clipboardHistory(state.query);
    if (request !== clipboardRequest) return;
    state.clipboardHistory = history;
    state.clipboardReadError = false;
  } catch (reason) {
    if (request !== clipboardRequest) return;
    console.error(reason);
    state.clipboardHistory = null;
    state.clipboardReadError = true;
  }
  render();
}
async function runClipboardAction(action: "copy" | "clear" | "pin" | "paste" | "plain", id = "", pinned = false) {
  const status = state.clipboardHistory?.clipboardStatus;
  if (state.page !== "clipboard" || !status || state.clipboardBusy) return;
  if ((action === "paste" || action === "plain") && displayedClipboard?.pasteTarget?.version !== state.clipboardHistory?.pasteTarget?.version) {
    state.clipboardError = "目标应用已变化，请返回编辑位置后重新打开剪贴板。"; render(); return;
  }
  const request = ++clipboardRequest;
  const mode = state.clipboardMode;
  const isCurrent = () => request === clipboardRequest && mode === state.clipboardMode && !document.hidden;
  state.clipboardBusy = true;
  state.clipboardError = undefined;
  if (action === "clear") setClipboardCopyFeedback();
  render();
  try {
    if (action === "copy") {
      await System.copyClipboardHistory(id);
      if (isCurrent()) setClipboardCopyFeedback(id);
    } else if (action === "paste" || action === "plain") {
      await System.pasteClipboardHistory(id, action === "plain", state.clipboardHistory?.pasteTarget?.version ?? 0);
    } else if (action === "pin") {
      await System.setClipboardPinned(id, pinned);
    } else {
      await System.clearClipboardHistory();
    }
  } catch (reason) {
    console.error(reason);
    if (isCurrent()) {
      setClipboardCopyFeedback();
      state.clipboardError = action === "paste" || action === "plain" ? pasteError(reason) : { copy: "无法复制这条记录，请重新搜索。", clear: "无法清空剪贴板历史。", pin: "无法更新置顶状态。" }[action];
    }
  } finally {
    state.clipboardBusy = false;
    void loadClipboard();
    render();
  }
}
function setClipboardMode(mode: "history" | "snippets") {
  if ((state.clipboardMode ?? "history") === mode) return;
  state.clipboardMode = mode;
  state.clipboardError = undefined;
  setClipboardCopyFeedback();
  el("content-scroll").scrollTop = 0;
  render(true);
}
async function setLauncher(enabled: boolean, files: boolean, shortcut: string) {
  if (state.launcherBusy) return;
  launcherRequest++;
  state.launcherBusy = true; state.launcherError = ""; render();
  try { state.launcher = await System.setLauncher(enabled, files, shortcut); }
  catch (reason) { state.launcherError = `${t("无法设置启动器：")}${String(reason)}`; }
  finally { state.launcherBusy = false; render(); }
}
async function setLauncherWeChat(enabled: boolean) {
  if (state.launcherBusy) return;
  launcherRequest++;
  state.launcherBusy = true; state.launcherError = ""; render();
  try { state.launcher = await System.setLauncherWeChat(enabled); }
  catch (reason) { state.launcherError = `${t("无法设置启动器：")}${String(reason)}`; }
  finally { state.launcherBusy = false; render(); }
}
async function setLauncherAppearance(appearance: import("./mygo").LauncherAppearance) {
  if (state.launcherBusy) return;
  launcherRequest++;
  state.launcherBusy = true; state.launcherError = ""; render();
  try { state.launcher = await System.setLauncherAppearance(appearance); }
  catch (reason) { state.launcherError = `${t("无法设置启动器：")}${String(reason)}`; }
  finally { state.launcherBusy = false; render(); }
}
async function toggleStartup() {
  if (state.startupBusy || !state.startup?.available) return;
  startupRequest++;
  state.startupBusy = true; state.startupError = ""; render();
  try { state.startup = await System.setOpenAtLogin(!state.startup.enabled); }
  catch (reason) { state.startupError = `${t("无法设置开机自启动：")}${String(reason)}`; }
  finally { state.startupBusy = false; render(); }
}
let trayPreviewRequest = 0;
async function refreshTrayPreview() {
  const request = ++trayPreviewRequest;
  const preview = await System.menuBarPreview([...state.menuBarDraft], state.batteryIconDraft).catch(() => null);
  const same = preview === state.trayPreview || (
    preview != null && state.trayPreview != null &&
    preview.text === state.trayPreview.text &&
    preview.image === state.trayPreview.image
  );
  if (request === trayPreviewRequest && !same) {
    state.trayPreview = preview;
    if (state.page === "settings") render();
  }
}
function resetSettingsDrafts(saved: Preferences) {
  state.chargeManagementDraft = saved.chargeManagement;
  state.energyThresholdDraft = saved.energyThreshold;
  state.batteryIconDraft = saved.batteryIcon;
  state.alertDraft = { ...saved.alerts };
  state.displayKeysDraft = saved.displayKeys;
  state.updateProxyDraft = saved.updateUseSystemProxy; state.menuBarDraft = [...saved.menuBarItems]; state.languageDraft = saved.language as Language;
  state.sidebarToolsDraft = { ...saved.sidebarTools };
}
function toggleSidebarTool(tool: keyof Preferences["sidebarTools"]) {
  state.sidebarToolsDraft[tool] = !state.sidebarToolsDraft[tool];
  renderSidebarTools();
  render();
  void saveSettings();
}
// Settings save on every change; changes made while a save is in flight are picked up by the loop.
async function saveSettings() {
  if (state.preferencesBusy || !preferencesDirty(state)) return;
  state.preferencesBusy = true; state.preferencesError = "";
  try {
    while (state.preferences && preferencesDirty(state)) {
      const pending = {
        chargeManagement: state.chargeManagementDraft,
        alerts: { ...state.alertDraft },
        displayKeys: state.displayKeysDraft,
        menuBarItems: [...state.menuBarDraft],
        energyThreshold: state.energyThresholdDraft,
        batteryIcon: state.batteryIconDraft,
        language: state.languageDraft,
        updateUseSystemProxy: state.updateProxyDraft,
        sidebarTools: { ...state.sidebarToolsDraft },
      };
      const managementChanged = pending.chargeManagement !== state.preferences.chargeManagement;
      try {
        const thresholdChanged = pending.energyThreshold !== state.preferences.energyThreshold;
        state.preferences = await System.savePreferences(pending);
        if (managementChanged && state.page !== "energy") state.care = undefined;
        if ((thresholdChanged || managementChanged) && needsBatteryCare()) void loadBatteryCare(true);
      } catch (reason) {
        restoreFailedPreferences(state, state.preferences, pending);
        if (managementChanged && needsBatteryCare()) void loadBatteryCare(true);
        renderSidebarTools();
        state.preferencesError = managementChanged
          ? t(pending.chargeManagement ? "充电管理未开启。{{error}}" : "充电管理未关闭。{{error}}", { error: String(reason) })
          : `${t("保存失败，设置已恢复：")}${String(reason)}${t("。请重试。")}`;
      }
    }
  } finally { state.preferencesBusy = false; render(); void refreshTrayPreview(); }
}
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
    state.displayKeysDraft = !state.displayKeysDraft;
    render();
    void saveSettings().then(() => loadDisplays(false));
    return;
  }
  if (button.dataset.deviceAction) { void deviceAction(button.dataset.deviceAction, button.dataset.deviceId || ""); return; }
  if (button.dataset.deviceSettings) { void openDeviceSettings(button.dataset.deviceSettings); return; }
  if (button.dataset.clipboardPaste) { void runClipboardAction("paste", button.dataset.clipboardPaste); return; }
  if (button.dataset.clipboardPlain) { void runClipboardAction("plain", button.dataset.clipboardPlain); return; }
  if (button.dataset.clipboardId) { void runClipboardAction("copy", button.dataset.clipboardId); return; }
  if (button.dataset.clipboardPin) { void runClipboardAction("pin", button.dataset.clipboardPin, button.getAttribute("aria-pressed") !== "true"); return; }
  if (button.dataset.clipboardSnippet) {
    const id = button.dataset.clipboardSnippet;
    if (state.clipboardHistory && !state.clipboardBusy) showClipboardSnippetDialog(async name => {
      await System.saveClipboardSnippet(id, name);
      await loadClipboard();
    });
    return;
  }
  if (button.dataset.clipboardPreview) {
    if (state.clipboardHistory) showClipboardPreview(button.dataset.clipboardPreview);
    return;
  }
  if (button.dataset.action === "toggle-startup") { void toggleStartup(); return; }
  if (button.dataset.action === "load-startup") { void loadStartupSettings(); return; }
  if (button.dataset.action === "toggle-launcher" && state.launcher) { void setLauncher(!state.launcher.enabled, state.launcher.files, state.launcher.shortcut); return; }
  if (button.dataset.action === "toggle-launcher-files" && state.launcher) { void setLauncher(state.launcher.enabled, !state.launcher.files, state.launcher.shortcut); return; }
  if (button.dataset.action === "toggle-launcher-wechat" && state.launcher) { void setLauncherWeChat(!state.launcher.weChat); return; }
  if (button.dataset.action === "open-shortcut-settings") { void System.openShortcutSettings().catch(reason => { state.launcherError = String(reason); render(); }); return; }
  if (button.dataset.action === "toggle-update-proxy") { state.updateProxyDraft = !state.updateProxyDraft; render(); void saveSettings(); return; }
  if (button.dataset.action === "toggle-charge-management") {
    if (!state.preferences || state.chargeBusy || state.preferencesBusy) return;
    state.chargeManagementDraft = !state.preferences.chargeManagement;
    state.chargeDraft = undefined;
    state.chargeError = "";
    render(); void saveSettings(); return;
  }
  const alertKind = alertKinds.find(kind => button.dataset.action === `toggle-alert-${kind}`);
  if (alertKind) {
    state.alertDraft[alertKind] = !state.alertDraft[alertKind];
    render(); void saveSettings(); return;
  }
  if (button.dataset.energyThreshold != null) {
    state.energyThresholdDraft = Number(button.dataset.energyThreshold);
    render(); void saveSettings(); return;
  }
  if (button.dataset.action === "toggle-battery-percent" || button.dataset.action === "toggle-low-power-color") {
    const key = button.dataset.action === "toggle-battery-percent" ? "showPercent" : "lowPowerColor";
    state.batteryIconDraft = { ...state.batteryIconDraft, [key]: !state.batteryIconDraft[key] };
    render(); void saveSettings(); return;
  }
  if (button.dataset.metric) {
    const selected = new Set(state.menuBarDraft);
    if (selected.has(button.dataset.metric)) selected.delete(button.dataset.metric); else selected.add(button.dataset.metric);
    state.menuBarDraft = menuBarChoices.map(([id]) => id).filter(id => selected.has(id)); render(); void saveSettings(); return;
  }
  if (button.dataset.page) { void navigate(button.dataset.page as Page); return; }
  if (button.dataset.app) { void navigate("processes", { app: button.dataset.app }); return; }
  if (button.dataset.process) { void navigate("processes", { pid: Number(button.dataset.process), identity: button.dataset.identity || "" }); return; }
  if (button.dataset.processScope) { state.processScope = button.dataset.processScope as ViewState["processScope"]; state.onlyMine = false; renderListFromTop(true); return; }
  if (button.dataset.processSort) { const key = button.dataset.processSort as NonNullable<ViewState["processOrder"]>["key"]; state.processOrder = { key, descending: state.processOrder?.key === key ? !state.processOrder.descending : key !== "name" }; renderListFromTop(); return; }
  if (button.dataset.connectionMode) { state.connectionMode = button.dataset.connectionMode as "all" | "ports"; state.query = ""; state.portMessage = undefined; state.portAction = undefined; render(true); return; }
  if (button.dataset.favoritePort) { void toggleFavoritePort(Number(button.dataset.favoritePort)); return; }
  if (button.dataset.copyPort) { void copyPortAddress(button.dataset.copyPort); return; }
  if (button.dataset.portProcess && button.dataset.identity) { void inspectPortProcess(Number(button.dataset.portProcess), button.dataset.identity); return; }
  if (button.dataset.closePort) { void closePortProcess(button.dataset.closePort); return; }
  if (button.dataset.portScope) { state.portScope = button.dataset.portScope as ViewState["portScope"]; render(); return; }
  if (button.dataset.portQuery) { state.query = `:${button.dataset.portQuery}`; state.portScope = "all"; render(true); return; }
  if (button.dataset.connectionSort) { state.connectionSort = nextConnectionSort(state.connectionSort, button.dataset.connectionSort as ConnectionSortKey); renderListFromTop(); return; }
  if (button.dataset.range) { state.range = Number(button.dataset.range); render(); return; }
  switch (button.dataset.action) {
    case "open-charge-settings": void openChargeSettings(); break;
    case "toggle-sidebar-calculator": toggleSidebarTool("calculator"); break;
    case "toggle-sidebar-clipboard": toggleSidebarTool("clipboard"); break;
    case "load-port-favorites": void loadPortFavorites(); break;
    case "clear-port-filters": state.query = ""; state.portScope = "all"; render(true); break;
    case "quit-process": void terminateSelectedProcess(false); break;
    case "force-quit-process": void terminateSelectedProcess(true); break;
    case "close-process": state.selectedProcess = null; render(); break;
    case "pause": state.paused = !state.paused; render(); if (!state.paused) void refresh(); break;
    case "refresh": void refresh(); break;
    case "open-full-disk-access": void openFullDiskAccessSettings(); break;
    case "hide": void hide(); break;
    case "load-launcher": void loadLauncherSettings(); break;
    case "clipboard-accessibility": void System.menuBarPermission("accessibility").catch(() => { state.clipboardError = "请允许辅助功能权限后再粘贴。"; render(); }); break;
    case "load-clipboard": void loadClipboard(); break;
    case "clear-clipboard": void runClipboardAction("clear"); break;
    case "clipboard-show-history": setClipboardMode("history"); break;
    case "clipboard-show-snippets": setClipboardMode("snippets"); break;
    case "load-settings": void loadSettings(); break;
    case "check-updates": void System.checkForUpdates().catch(reason => error(`${t("无法打开更新窗口：")}${String(reason)}`, "action")); break;
  }
});
el("page-filters").addEventListener("input", event => {
  const input = event.target as HTMLInputElement;
  if (input.id === "search") {
    state.query = input.value;
    state.processTarget = undefined;
    if (state.page === "clipboard") {
      clipboardRequest++;
      state.clipboardHistory = null;
      state.clipboardReadError = false;
      state.clipboardError = undefined;
      setClipboardCopyFeedback();
      render();
      clipboardSearch = loadClipboard();
    } else renderListFromTop();
  }
});
el("page-filters").addEventListener("change", event => {
  const input = event.target as HTMLInputElement;
  if (input.id === "only-mine") {
    state.onlyMine = input.checked;
    renderListFromTop();
  }
});
installDropdown("battery-style", style => {
  state.batteryIconDraft = { ...state.batteryIconDraft, style };
  render(); void saveSettings();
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
  if (state.page !== "clipboard" || event.isComposing || event.altKey || !["Enter", "ArrowDown", "ArrowUp"].includes(event.key)) return;
  const target = event.target as HTMLElement;
  const fromSearch = target.id === "search";
  if (!fromSearch && !target.dataset.clipboardPaste) return;
  const entries = Array.from(document.querySelectorAll<HTMLButtonElement>("[data-clipboard-paste]"));
  if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    event.preventDefault();
    const direction = event.key === "ArrowDown" ? 1 : -1;
    const index = entries.indexOf(target as HTMLButtonElement);
    const next = fromSearch ? (direction === 1 ? 0 : entries.length - 1) : index + direction;
    (entries[next] ?? el("search")).focus();
  } else if (event.key === "Enter") {
    event.preventDefault();
    if (event.repeat) return;
    const request = clipboardRequest;
    // A typed query can still be loading. Background refreshes must keep the visible row.
    const typed = fromSearch && !state.clipboardHistory;
    const id = typed ? undefined : (fromSearch ? entries[0] : target)?.dataset.clipboardPaste;
    if (!typed && (!id || displayedClipboard !== state.clipboardHistory)) return;
    void clipboardSearch.then(async () => {
      if (typed) await new Promise<void>(resolve => requestAnimationFrame(() => resolve()));
      if (request !== clipboardRequest || document.activeElement !== target || state.clipboardReadError) return;
      const history = displayedClipboard;
      if (history !== state.clipboardHistory) return;
      const rows = state.clipboardMode === "snippets" ? history?.clipboardSnippets : history?.items;
      const item = id ? rows?.find(row => row.id === id) : rows?.[0];
      if (!item) return;
      const intent = clipboardIntent(event.metaKey || event.ctrlKey, event.shiftKey, !!item.clipboardImage && !item.clipboardImageText);
      if (intent === "unsupported") { state.clipboardError = "只有文本可以去除格式。"; render(); return; }
      void runClipboardAction(intent, item.id);
    });
  }
});
document.addEventListener("keydown", event => {
  if ((event.metaKey || event.ctrlKey) && event.key === ",") { event.preventDefault(); void navigate("settings"); }
});
const refreshChartInspection = bindChartInspection(el("page-body"), state);
bindAppUninstall(el("page-body"), render);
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
    if (state.page === "clipboard") {
      if (document.hidden) {
        clearClipboardView();
        el("page-body").replaceChildren();
        renderedBody = "";
      } else void loadClipboard();
    }
    if (!document.hidden && queuedSnapshot && !state.paused) void receive(queuedSnapshot);
    if (!document.hidden && state.page === "settings") void loadSettingsStatus();
    if (!document.hidden && state.page === "launcher") void loadLauncherSettings();
  });
  window.addEventListener("focus", () => {
    if (state.page === "clipboard") void loadClipboard();
    if (state.page === "settings") void loadSettingsStatus();
    if (state.page === "launcher") void loadLauncherSettings();
    if (state.page === "devices") void loadDevices(true);
  });
  const off = events.metricsChanged.on(snapshot => { void receive(snapshot); });
  const offAlerts = events.alertErrorChanged.on(status => {
    alertRequest++;
    state.alertError = status;
    if (state.page === "settings") render();
  });
  const offSettings = events.settingsOpened.on(() => { void navigate("settings"); });
  // Initialize can flush a queued menu action before the first snapshot returns.
  const initialRefresh = Promise.resolve().then(() => refresh());
  const offChargePolicy = events.chargePolicyChanged.on(() => {
    if (needsBatteryCare() && !state.chargeBusy && !state.paused && state.chargeManagementDraft === state.preferences?.chargeManagement) void loadBatteryCare(true);
  });
  const offChargeSettings = events.chargeSettingsOpened.on(() => { void initialRefresh.then(openChargeSettings); });
  const offMenuBarSettings = events.menuBarSettingsOpened.on(() => { void navigate("menubar"); });
  const offClipboard = events.clipboardHistoryChanged.on(() => { void loadClipboard(); });
  const offCalculator = events.calculatorOpened.on(expression => {
    calculatorDraft.imports.push({ expression });
    if (state.page === "calculator" && !navigationTarget) render();
    else void navigate("calculator");
  });
  window.addEventListener("pagehide", () => { stopped = true; off(); offAlerts(); offSettings(); offChargePolicy(); offChargeSettings(); offMenuBarSettings(); offClipboard(); offCalculator(); offLocale(); }, { once: true });
  void loadSettings();
} else {
  el("machine-detail").textContent = t("浏览器预览");
  error(t("实时数据仅在 RockshinOps 桌面应用中可用。请运行 bun run dev 启动应用。"));
}
