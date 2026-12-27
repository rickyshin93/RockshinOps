import { locale, onLocaleChange } from "mygo-runtime";
import { ArrowLeftRight, Bluetooth, Calculator, ClipboardList, Coffee, LockKeyhole, Moon, Activity, createElement } from "lucide";
import { Clipboard, Launcher, MenuBar, events, type LauncherAppearance, type LauncherResult, type PasteTarget } from "./mygo";
import { isDarkLauncherTheme, normalizeLauncherAppearance } from "./launcher-appearance";
import { processIntent } from "./launcher-intent";
import { launcherCatalogs } from "./launcher-catalogs";
import { resolveLanguage } from "./i18n-language";
import { formatCalculation } from "./calculation-format";
import { clipboardImageURL, clipboardWarningKey, clipboardIntent, pasteError } from "./clipboard-ui";
import clipboardModeIconURL from "./assets/launcher-clipboard-icon.png";

// The panel stays light: plain DOM and the extracted shared catalog subset, no React or i18next.
const catalogs = launcherCatalogs;
let language: "en" | "zh" = "en";
const t = (key: string) => catalogs[language][key] ?? key;
const isMac = navigator.userAgent.includes("Mac");
const modifier = (event: KeyboardEvent | MouseEvent) => isMac ? event.metaKey : event.ctrlKey;

const input = document.getElementById("launcher-input") as HTMLInputElement;
const list = document.getElementById("launcher-results") as HTMLUListElement;
const resultsScroll = document.getElementById("launcher-results-scroll") as HTMLDivElement;
const highlight = document.getElementById("launcher-highlight") as HTMLDivElement;
const reduceMotion = matchMedia("(prefers-reduced-motion: reduce)");
const empty = document.getElementById("launcher-empty") as HTMLParagraphElement;
const card = document.getElementById("launcher") as HTMLDivElement;
const modeButton = document.getElementById("launcher-mode") as HTMLButtonElement;
const modeIcon = document.createElement("img");
modeIcon.src = clipboardModeIconURL;
modeIcon.alt = "";
modeIcon.draggable = false;
modeIcon.decoding = "async";
modeIcon.setAttribute("aria-hidden", "true");
modeButton.append(modeIcon);
const clipboardControls = document.getElementById("launcher-clipboard-controls") as HTMLDivElement;
const clearButton = document.getElementById("launcher-clear") as HTMLButtonElement;

const targetLabel = document.getElementById("launcher-paste-target")!;
const permission = document.getElementById("launcher-permission") as HTMLButtonElement;
let pasteTarget: PasteTarget | undefined;
let confirming = "";
let renderedConfirmation = "";
let refreshingClipboard = false;
let results: LauncherResult[] = [];
let selected = 0;
let request = Promise.resolve();
let operation = request;
let refreshFor: Promise<void> | undefined;
let displayed: Promise<void>;
let displayedQuery = "";
let feedback = "";
let opening: { workspaceLaunch: boolean } | null = null;
let clipboardMode = false;
let clipboardStatus: string | undefined;
let clipboardCount = 0;
let clipboardPinnedCount = 0;
let clipboardWarning = "";
let clipboardBusy = false;
let visible = false;
let presentation = 0;
let resultRows = new Map<string, { item: LauncherResult; element: HTMLLIElement }>();
let resizeFrame = 0;
let lastHeight = 0;
let waitingForPointer = false;

function applyAppearance(appearance?: Partial<LauncherAppearance> | null) {
  const next = normalizeLauncherAppearance(appearance);
  card.dataset.theme = next.theme;
  card.dataset.fontSize = next.fontSize;
  card.dataset.radius = next.radius;
  card.dataset.separation = next.separation;
  document.documentElement.style.colorScheme = isDarkLauncherTheme(next.theme) ? "dark" : "light";
  lastHeight = 0;
  render();
}

function applyLanguage(tag: string) {
  const next = resolveLanguage([tag]);
  if (language === next) return;
  resultRows.clear();
  language = next;
  document.documentElement.lang = language;
  render();
}

// Apps draw their own icon; files and folders a generic icon of their type, cached per type.
function iconURL(r: LauncherResult): string {
  if (r.kind === "app") return `appicon://localhost/?path=${encodeURIComponent(r.path)}`;
  if (r.kind === "folder") return "appicon://localhost/type?folder=1";
  const dot = r.title.lastIndexOf(".");
  const ext = dot > 0 ? r.title.slice(dot + 1).toLowerCase() : "";
  return `appicon://localhost/type?ext=${/^[a-z0-9]{1,16}$/.test(ext) ? ext : ""}`;
}

const quickIcons = new Map([["conversion", ArrowLeftRight], ["bluetooth", Bluetooth], ["awake", Coffee], ["lock", LockKeyhole], ["theme", Moon], ["process", Activity], ["calculation", Calculator], ["clipboard", ClipboardList]]);

function resultIcon(r: LauncherResult) {
  if (r.clipboardImage) {
    const image = document.createElement("img");
    image.className = "launcher-image";
    image.alt = "";
    image.src = clipboardImageURL(r.id);
    return image;
  }
  const symbol = quickIcons.get(r.kind);
  if (symbol) {
    const icon = createElement(symbol);
    icon.setAttribute("class", "launcher-result-icon");
    icon.setAttribute("aria-hidden", "true");
    return icon;
  }
  const img = document.createElement("img");
  img.alt = "";
  img.src = iconURL(r);
  img.onerror = () => { img.style.visibility = "hidden"; };
  return img;
}

function actionHint(label: string, modified: boolean | "shift" = false): HTMLElement {
  const action = document.createElement("span");
  action.className = modified ? "launcher-action launcher-action-secondary" : "launcher-action";
  const text = document.createElement("span");
  text.className = "launcher-action-label";
  text.textContent = t(label);
  const keys = document.createElement("span");
  keys.className = "launcher-keys";
  keys.setAttribute("aria-hidden", "true");
  if (modified) {
    const modifierKey = document.createElement("kbd");
    modifierKey.className = "launcher-keycap";
    modifierKey.textContent = modified === "shift" ? "⇧" : isMac ? "⌘" : "Ctrl";
    keys.append(modifierKey);
  }
  const returnKey = document.createElement("kbd");
  returnKey.className = "launcher-keycap";
  returnKey.innerHTML = '<svg viewBox="0 0 16 16"><path d="M12.5 4v3a2 2 0 0 1-2 2H3.5m2.5-2.5L3.5 9 6 11.5"/></svg>';
  keys.append(returnKey);
  action.append(text, keys);
  return action;
}

function row(r: LauncherResult): HTMLLIElement {
  const li = document.createElement("li");
  if (r.kind === "calculation") li.className = "launcher-calculation";
  if (r.kind === "clipboard") li.className = "launcher-clipboard";
  li.setAttribute("role", "option");
  li.dataset.kind = r.kind;
  const copy = document.createElement("div");
  copy.className = "launcher-copy";
  const title = document.createElement("span");
  title.className = "launcher-title";
  title.textContent = r.kind === "calculation" ? formatCalculation({ value: r.title, approximate: !!r.approximate }, language, r.grouping)
    : r.kind === "conversion" && r.approximate ? `≈ ${r.title}` : r.title;
  const subtitle = document.createElement("span");
  subtitle.className = "launcher-subtitle";
  subtitle.textContent = r.subtitle;
  copy.append(title, subtitle);
  const hint = document.createElement("span");
  hint.className = "launcher-hint";
  if (r.kind === "calculation") {
    hint.append(actionHint("复制结果"), actionHint("在计算器中打开", true));
  } else if (r.kind === "clipboard") {
    hint.append(actionHint("粘贴"));
    if (!r.clipboardImage || r.clipboardImageText) hint.append(actionHint("纯文本", "shift"));
    hint.append(actionHint("复制", true));
  } else if (r.kind === "conversion") {
    hint.append(actionHint("复制结果"));
  } else if (r.id.startsWith("quick:")) {
    if (r.action) hint.append(actionHint(r.action));
  } else {
    hint.append(actionHint("打开"));
    if (r.kind !== "app") hint.append(actionHint(isMac ? "在访达中显示" : "在文件夹中显示", true));
  }
  li.append(resultIcon(r), copy, hint);
  li.addEventListener("pointerenter", event => {
    if (!waitingForPointer && event.pointerType !== "touch") selectRow(Number(li.dataset.index), true);
  });
  li.addEventListener("click", event => {
    selectRow(Number(li.dataset.index));
    input.focus();
    if (!clipboardMode || displayed === request) void open(modifier(event) ? "reveal" : "open", r.id, event.shiftKey);
  });
  return li;
}

function markRow(element: Element | null, active: boolean) {
  const value = String(active);
  if (element && element.getAttribute("aria-selected") !== value) element.setAttribute("aria-selected", value);
}

function updateActiveDescendant() {
  input.setAttribute("aria-activedescendant", list.children.item(selected)?.id ?? "");
}

function positionHighlight(slide = false) {
  highlight.classList.toggle("no-transition", !slide || reduceMotion.matches);
  highlight.style.transform = `translate3d(0, ${selected * 100}%, 0)`;
}

function selectRow(index: number, pointer = false) {
  if (index === selected) return;
  if (confirming) { confirming = ""; render(); }
  markRow(list.children.item(selected), false);
  selected = index;
  markRow(list.children.item(selected), true);
  updateActiveDescendant();
  positionHighlight(pointer);
}

function resumePointerSelection(event: PointerEvent) {
  if (event.pointerType === "touch") return;
  waitingForPointer = false;
  list.removeEventListener("pointermove", resumePointerSelection);
  const element = (event.target as Element).closest<HTMLLIElement>("li");
  if (element?.parentElement === list) selectRow(Number(element.dataset.index), true);
}

// A new list or keyboard move can change which row lies under a parked pointer.
// Let actual movement take over, including movement within that same row.
function waitForPointer() {
  if (waitingForPointer) return;
  waitingForPointer = true;
  list.addEventListener("pointermove", resumePointerSelection);
}

function updateRow(element: HTMLLIElement, index: number) {
  if (element.dataset.index !== String(index)) {
    element.dataset.index = String(index);
    element.id = `launcher-item-${index}`;
  }
  markRow(element, index === selected);
}

function sameRow(a: LauncherResult, b: LauncherResult) {
  return a.id === b.id && a.kind === b.kind && a.title === b.title && a.subtitle === b.subtitle && a.path === b.path
    && a.action === b.action && a.approximate === b.approximate && a.grouping === b.grouping
    && a.clipboardImage === b.clipboardImage && a.clipboardImageText === b.clipboardImageText;
}

function renderRows() {
  const previous = resultRows;
  resultRows = new Map();
  const removed = new Set(list.children);
  for (const item of results) {
    const cached = previous.get(item.id);
    const element = cached && sameRow(cached.item, item) ? cached.element : row(item);
    resultRows.set(item.id, { item, element });
    removed.delete(element);
  }
  // Keep matching rows connected when the same results arrive on reopen or filter.
  for (const child of removed) child.remove();
  let index = 0;
  for (const { element } of resultRows.values()) {
    updateRow(element, index);
    const current = list.children.item(index++);
    if (current !== element) list.insertBefore(element, current);
  }
}

function render() {
  card.dataset.clipboard = String(clipboardMode);
  input.placeholder = t(clipboardMode ? "搜索剪贴板历史" : "搜索应用、文件、动作或换算");
  input.setAttribute("aria-label", input.placeholder);
  modeButton.hidden = !isMac;
  modeButton.setAttribute("aria-pressed", String(clipboardMode));
  modeButton.setAttribute("aria-label", t(clipboardMode ? "应用和文件" : "剪贴板"));
  modeButton.title = `${t(clipboardMode ? "搜索应用、文件、动作或换算" : "剪贴板历史")} (⌘4)`;
  clipboardControls.hidden = !clipboardMode || !clipboardStatus;
  permission.hidden = pasteTarget?.accessible !== false;
  permission.textContent = t("允许辅助功能");
  targetLabel.textContent = pasteTarget?.name ? t("粘贴到 {{app}}").replace("{{app}}", pasteTarget.name) : t("请先在目标应用中放置光标。");
  clearButton.textContent = t(clipboardPinnedCount ? "清空未置顶历史" : "清空历史");
  clearButton.disabled = clipboardBusy || clipboardCount <= clipboardPinnedCount;
  renderRows();
  resultsScroll.hidden = results.length === 0;
  positionHighlight();
  const confirm = confirming && results[selected]?.confirmation;
  if (!confirm) renderedConfirmation = "";
  card.dataset.confirming = String(!!confirm);
  let message = confirm ? confirm + " " + t("回车确认，Esc 取消。") : feedback;
  if (!message && clipboardMode) {
    if (clipboardStatus === "permission") message = "请在 macOS 系统设置中始终允许 RockshinOps 访问剪贴板。";
    else if (clipboardWarning) message = clipboardWarning;
    else if (clipboardStatus && results.length === 0) {
      message = input.value.trim() ? "没有找到匹配的结果" : "复制文本或图片，即可在这里找回。";
    }
  } else if (!message && results.length === 0 && input.value.trim()) {
    message = "没有找到匹配的结果";
  }
  empty.hidden = !message;
  empty.textContent = message ? t(message) : "";
  if (confirm) list.children[selected]?.scrollIntoView({ block: "nearest" });
  input.setAttribute("aria-expanded", String(results.length > 0));
  updateActiveDescendant();
  if (resizeFrame) return;
  resizeFrame = requestAnimationFrame(() => {
    resizeFrame = 0;
    renderedConfirmation = confirming;
    const style = getComputedStyle(document.body);
    const height = Math.ceil(card.getBoundingClientRect().height + parseFloat(style.paddingTop) + parseFloat(style.paddingBottom));
    if (height === lastHeight) return;
    lastHeight = height;
    void Launcher.launcherResize(height);
  });
}

function search(preserveSelection = false, openFailure = "") {
  const wasConfirming = !!confirming;
  const previousFeedback = feedback;
  confirming = renderedConfirmation = "";
  refreshingClipboard = clipboardMode && preserveSelection;
  feedback = "";
  if (wasConfirming) render();
  const query = input.value;
  const clipboard = clipboardMode;
  const initialSelection = selected;
  const next = operation.then(async () => {
    if (next !== request) return;
    const found = await (clipboard ? Launcher.launcherClipboardQuery(query) : Launcher.launcherQuery(query));
    if (next !== request) return;
    const keepSelection = displayedQuery === query && (preserveSelection || selected !== initialSelection);
    const selectedId = keepSelection ? results[selected]?.id : undefined;
    const previous = results;
    results = found.items;
    pasteTarget = found.pasteTarget;
    feedback = openFailure || found.message || "";
    clipboardStatus = found.clipboardStatus;
    clipboardCount = found.clipboardCount ?? 0;
    clipboardPinnedCount = found.clipboardPinnedCount ?? 0;
    clipboardWarning = clipboardWarningKey(found.clipboardWarning);
    if (found.calculatorError) {
      console.error(found.calculatorError);
      feedback = "无法读取计算器设置，应用和文件仍可搜索。";
    }
    refreshingClipboard = false;
    displayed = next;
    if (preserveSelection && !clipboard && displayedQuery === query && previousFeedback === feedback
      && previous.length === results.length && results.every((item, i) => sameRow(previous[i]!, item))) return;
    displayedQuery = query;
    selected = Math.max(0, selectedId ? results.findIndex(item => item.id === selectedId) : 0);
    waitForPointer();
    render();
    if (selected > 0) list.children[selected]?.scrollIntoView({ block: "nearest" });
    else resultsScroll.scrollTop = 0;
  }).catch(reason => {
    if (next !== request) return;
    console.error(reason);
    results = [];
    selected = 0;
    refreshingClipboard = false;
    clearClipboardStatus();
    feedback = "搜索失败，请重试。";
    render();
  });
  request = next;
  operation = next;
}

async function open(action: "open" | "reveal" | "copy", intended: string | undefined, shift = false, confirmedAtKeyDown = "") {
  const current = request;
  // A live refresh can reorder or replace the row the user just chose.
  await current;
  if (opening || current !== request || displayed !== current || !visible) return;
  const r = results[selected];
  if (!r || (intended && r.id !== intended) || (r.kind === "clipboard" && clipboardBusy)) return;
  let resultAction: string = action;
  if (r.kind === "calculation") resultAction = action === "reveal" ? "calculator" : "copy";
  if (r.kind === "conversion") resultAction = "copy";
  if (r.kind === "clipboard") {
    resultAction = clipboardIntent(action !== "open", shift, !!r.clipboardImage && !r.clipboardImageText);
    if (resultAction === "unsupported") { feedback = "只有文本可以去除格式。"; render(); return; }
  } else if (r.id.startsWith("quick:") && r.kind !== "conversion") {
    if (action !== "open" || shift || !r.action) return;
    const intent = processIntent(r, confirmedAtKeyDown, confirming);
    if (intent === "review") { confirming = r.id; render(); return; }
    confirming = renderedConfirmation = "";
    if (intent === "confirm") render();
    resultAction = intent;
  }
  const pending = { workspaceLaunch: isMac && resultAction === "open" && ["app", "file", "folder"].includes(r.kind) };
  opening = pending;
  const paste = resultAction === "paste" || resultAction === "plain";
  const actionPromise = paste
    ? Clipboard.pasteClipboardHistory(r.id, resultAction === "plain", pasteTarget?.version ?? 0)
    : Launcher.launcherOpen(r.id, resultAction);
  if (!pending.workspaceLaunch) operation = actionPromise.catch(() => {});
  try { await actionPromise; }
  catch (reason) {
    if (opening === pending && current === request) {
      if (pending.workspaceLaunch && !visible) {
        // macOS restored this same panel after a failed open, keeping its selection.
        visible = true;
        input.focus();
      }
      if (paste) feedback = pasteError(reason);
      else if (r.id.startsWith("quick:")) feedback = reason instanceof Error ? reason.message : "操作失败，请重新搜索。";
      else feedback = r.kind === "calculation" ? "计算器操作失败，请重试。" : r.kind === "clipboard" ? "无法复制这条记录，请重新搜索。" : "无法打开启动器结果，请重试。";
      render();
      // A download may have been renamed while the panel was hidden for handoff.
      if (visible && resultAction === "open" && (r.kind === "file" || r.kind === "folder")) search(true, feedback);
    }
  } finally { if (opening === pending) opening = null; }
}

function resetClipboardView() {
  request = Promise.resolve();
  results = [];
  selected = 0;
  feedback = "";
  confirming = "";
  input.value = "";
  clearClipboardStatus();
}

function clearClipboardStatus() {
  pasteTarget = undefined;
  clipboardStatus = undefined;
  clipboardCount = 0;
  clipboardPinnedCount = 0;
  clipboardWarning = "";
}

function setMode(clipboard: boolean) {
  if (clipboard !== clipboardMode) {
    resetClipboardView();
    clipboardMode = clipboard;
    render();
  }
  input.focus();
  input.select();
  waitForPointer();
  selectRow(0);
  search();
}

modeButton.addEventListener("click", () => setMode(!clipboardMode));
async function clearClipboard() {
  if (clipboardBusy) return;
  clipboardBusy = true;
  render();
  const shown = presentation;
  const change = operation.then(() => Clipboard.clearClipboardHistory());
  operation = change.catch(() => {});
  try {
    await change;
    if (shown === presentation && clipboardMode) { resetClipboardView(); input.focus(); search(); render(); }
  } catch (reason) {
    console.error(reason);
    if (shown === presentation && clipboardMode) feedback = "无法清空剪贴板历史。";
  } finally { clipboardBusy = false; render(); }
}
permission.addEventListener("click", async () => {
  try { await MenuBar.menuBarPermission("accessibility"); }
  catch { feedback = "请允许辅助功能权限后再粘贴。"; render(); }
});
clearButton.addEventListener("click", () => { void clearClipboard(); });

input.addEventListener("input", () => search());
document.addEventListener("keydown", event => {
  if (isMac && !event.isComposing && event.metaKey && !event.altKey && !event.ctrlKey && !event.shiftKey && event.key === "4") {
    event.preventDefault();
    if (!event.repeat) setMode(!clipboardMode);
  }
});
input.addEventListener("keydown", event => {
  if (event.isComposing) return;
  if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    event.preventDefault();
    if (!results.length) return;
    waitForPointer();
    selectRow((selected + (event.key === "ArrowDown" ? 1 : results.length - 1)) % results.length);
    list.children[selected]?.scrollIntoView({ block: "nearest" });
  } else if (event.key === "Enter") {
    event.preventDefault();
    if (event.repeat || event.altKey || refreshingClipboard) return;
    const intended = displayedQuery === input.value ? results[selected]?.id : undefined;
    void open(modifier(event) ? "reveal" : "open", intended, event.shiftKey, renderedConfirmation);
  } else if (modifier(event) && event.key.toLowerCase() === "c" && input.selectionStart === input.selectionEnd && results.length) {
    event.preventDefault(); // with no text selected, copy the selected result
    if (!clipboardMode || displayed === request) void open("copy", results[selected]?.id);
  } else if (event.key === "Escape") {
    event.preventDefault();
    if (confirming) { confirming = ""; render(); }
    else if (input.value) { input.value = ""; search(); }
    else void Launcher.launcherHide();
  }
});

function show(clipboard: boolean) {
  presentation++;
  visible = true;
  if (opening?.workspaceLaunch) opening = null;
  setMode(clipboard);
}

events.launcherShown.on(show);
events.launcherHidden.on(() => {
  presentation++;
  visible = false;
  const wasConfirming = !!confirming;
  confirming = renderedConfirmation = "";
  if (clipboardMode) resetClipboardView();
  if (clipboardMode || wasConfirming) render();
});
events.clipboardHistoryChanged.on(() => {
  if (visible && clipboardMode && !clipboardBusy) search(true);
});
function canRefreshSearch() {
  return visible && !clipboardMode && !confirming && !opening && input.value.trim() !== "";
}

function refreshSearch() {
  if (!canRefreshSearch() || refreshFor === request) return;
  // Let the current search and any Enter waiting for it finish. A burst
  // needs only one follow-up, and typing another query supersedes it.
  const current = request;
  refreshFor = current;
  void current.then(() => queueMicrotask(() => {
    if (refreshFor !== current) return;
    refreshFor = undefined;
    if (current === request && canRefreshSearch()) search(true);
  }));
}
events.launcherAppsChanged.on(refreshSearch);
events.launcherFilesChanged.on(indexReady => {
  if (indexReady) { refreshSearch(); return; }
  if (clipboardMode) return;
  // Retire an in-flight response from the previous index before the panel can reopen.
  const pending = displayed !== request;
  if (pending) request = Promise.resolve();
  const kept = results.filter(item => item.kind !== "file" && item.kind !== "folder");
  if (kept.length !== results.length) {
    const selectedId = results[selected]?.id;
    results = kept;
    selected = Math.max(0, results.findIndex(item => item.id === selectedId));
    render();
  }
  if (pending && canRefreshSearch()) search(true);
});
events.launcherAppearanceChanged.on(appearance => { applyAppearance(appearance); });
onLocaleChange(applyLanguage);
reduceMotion.addEventListener("change", () => positionHighlight());
applyLanguage(locale());
// A prewarmed page stays idle. A shortcut arriving during load owns the mode.
void Launcher.launcherPanelState().then(state => {
  applyAppearance(state.appearance);
  if (!presentation && state.visible) show(state.clipboard);
}).catch(reason => {
  console.error(reason);
  applyAppearance();
});
