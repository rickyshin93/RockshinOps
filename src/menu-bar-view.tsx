import { Fragment, memo, useEffect, useLayoutEffect, useMemo, useRef, useState, type SetStateAction, type ReactNode, type KeyboardEvent, type ButtonHTMLAttributes, type PointerEvent as ReactPointerEvent } from "react";
import { useTranslation } from "react-i18next";
import { MenuBar, events, type MenuBarConfiguration, type Settings as MenuBarSettings, type State as MenuBarState, type Item as MenuBarItem, type Appearance } from "./mygo";
import { icon } from "./icons";
import { canMoveToSection, createMenuBarImageCache, currentMenuBarItem, type MenuBarIdentity, mergeMenuBarImages, moveMenuBarItem, pruneMenuBarImages, reconcileMenuBarState, recordMenuBarImage, trailingFixedIndex } from "./menu-bar-layout";
import { MenuBarIcon } from "./menu-bar-icon";
import { acceleratorFromEvent } from "./shortcut";

const sections = [["visible", "可见"], ["hidden", "隐藏"], ["alwaysHidden", "始终隐藏"]] as const;
const tabs = [["layout", "布局"], ["general", "通用"], ["appearance", "外观"], ["hotkeys", "快捷键"], ["advanced", "高级"]] as const;
type Tab = typeof tabs[number][0];
function ActionButton({ blocked, disabled, ...props }: ButtonHTMLAttributes<HTMLButtonElement> & { blocked: boolean }) {
  return <button {...props} disabled={disabled || blocked} data-pending={blocked && !disabled || undefined} />;
}
function Row({ label, description, lead, children }: { label: string; description?: string; lead?: ReactNode; children: ReactNode }) {
  return <div className={lead ? "settings-row with-lead" : "settings-row"}>{lead}<div className="setting-copy"><span className="setting-label">{label}</span>{description && <p>{description}</p>}</div><div className="setting-control">{children}</div></div>;
}
function Toggle({ label, on, disabled, change }: { label: string; on: boolean; disabled: boolean; change: () => void }) {
  return <button type="button" className="switch" role="switch" aria-label={label} aria-checked={on} data-pending={disabled || undefined} disabled={disabled} onClick={change}><span /></button>;
}
function Options({ label, value, choices, disabled, change }: { label: string; value: string; choices: readonly (readonly [string, string])[]; disabled: boolean; change: (v: string) => void }) {
  return <div className="segmented" role="radiogroup" aria-label={label}>{choices.map(([id, title]) => <label key={id}><input type="radio" checked={value === id} name={label} disabled={disabled} onChange={() => change(id)} /><span>{title}</span></label>)}</div>;
}
function errorMessage(reason: unknown) {
  return reason instanceof Error ? reason.message : String(reason);
}
function DelayInput({ label, value, min = 0, max, step = 1, disabled, change }: {
  label: string; value: number; min?: number; max: number; step?: number; disabled: boolean; change: (value: number) => Promise<boolean>;
}) {
  return <input key={value} aria-label={label} className="menu-number" type="number" min={min} max={max} step={step} required defaultValue={value} disabled={disabled}
    onBlur={async e => {
      const input = e.currentTarget;
      if (!input.checkValidity() || (input.valueAsNumber !== value && !await change(input.valueAsNumber))) input.value = String(value);
    }} />;
}
function Hotkey({ label, value, disabled, change }: { label: string; value: string; disabled: boolean; change: (v: string) => void }) {
  const { t } = useTranslation();
  const [recording, setRecording] = useState(false);
  function record(e: KeyboardEvent<HTMLButtonElement>) {
    if (!recording) return;
    e.preventDefault(); e.stopPropagation();
    if (e.key === "Escape") { setRecording(false); return; }
    const key = acceleratorFromEvent(e.nativeEvent);
    if (!key) return;
    if (key !== value) change(key);
    setRecording(false);
  }
  return <div className="menu-hotkey"><button type="button" className="secondary-button" data-pending={disabled || undefined} disabled={disabled} aria-label={`${label}: ${value || t("未设置")}`} onClick={e => { e.currentTarget.focus(); setRecording(true); }} onKeyDown={record} onBlur={() => setRecording(false)}>{recording ? t("按下组合键，Esc 取消") : value || t("录制快捷键")}</button>{value && <button type="button" className="text-button" data-pending={disabled || undefined} disabled={disabled} aria-label={`${t("清除")}: ${label}`} onClick={() => change("")}>{t("清除")}</button>}</div>;
}
export const MenuBarView = memo(function MenuBarView({ isMacOS, refreshSeconds }: { isMacOS: boolean; refreshSeconds: number }) {
  const { t } = useTranslation();
  const [config, setConfiguration] = useState<MenuBarConfiguration | null>(null);
  const images = useRef(createMenuBarImageCache());
  // Authoritative backend snapshot update: prunes superseded entries against the fresh snapshot, then overlays cached events.
  function setConfig(value: SetStateAction<MenuBarConfiguration | null>) {
    setConfiguration(old => {
      const next = typeof value === "function" ? value(old) : value;
      if (!next) return next;
      pruneMenuBarImages(images.current, next.state);
      const state = mergeMenuBarImages(next.state, images.current);
      return state === next.state ? next : { ...next, state };
    });
  }
  // Local UI/event overlay: merges cached images without pruning against an older snapshot.
  function setLocalConfig(value: SetStateAction<MenuBarConfiguration | null>) {
    setConfiguration(old => {
      const next = typeof value === "function" ? value(old) : value;
      if (!next) return next;
      const state = mergeMenuBarImages(next.state, images.current);
      return state === next.state ? next : { ...next, state };
    });
  }
  const [tab, setTab] = useState<Tab>("layout");
  const [busy, setBusy] = useState(false);
  const operation = useRef(false);
  const reading = useRef(false);
  const revision = useRef(0);
  const [error, setError] = useState("");
  const [readError, setReadError] = useState("");
  const [query, setQuery] = useState("");
  const [selection, setSelected] = useState<MenuBarIdentity | null>(null);
  const [drag, setDrag] = useState<MenuBarItem | null>(null);
  const [dragPreview, setDragPreview] = useState<MenuBarItem[] | null>(null);
  const pointer = useRef<{ id: number; item: MenuBarItem; x: number; y: number; dx: number; dy: number; ghost: HTMLElement | null; section: string; before: number; valid: boolean } | null>(null);
  const dragFrame = useRef(0);
  const dragging = useRef(false);
  const [moving, setMoving] = useState<number | null>(null);
  const blocked = busy || moving !== null;
  const savingColor = useRef(false);
  const queuedColor = useRef<Partial<MenuBarSettings> | null>(null);
  const layout = useRef<HTMLDivElement>(null);
  const positions = useRef<Map<number, { x: number; y: number }> | null>(null);
  const [theme, setTheme] = useState<"light" | "dark">("light");
  const [requestedScreenRecording, setRequestedScreenRecording] = useState(false);
  useEffect(() => {
    if (tab !== "layout") return;
    const cancelSelection = (event: globalThis.KeyboardEvent) => { if (event.key === "Escape") { cancelDrag(); setSelected(null); } };
    window.addEventListener("keydown", cancelSelection);
    return () => { window.removeEventListener("keydown", cancelSelection); cancelDrag(); };
  }, [tab]);
  useEffect(() => {
    if (!isMacOS) return;
    let active = true;
    const version = revision.current;
    const off = events.menuBarImageChanged.on(image => {
      if (!recordMenuBarImage(images.current, image)) return;
      setLocalConfig(old => old);
    });
    MenuBar.menuBarConfiguration().then(async value => {
      if (!active || version !== revision.current) return;
      setConfig(value);
      // Keep cached images visible, but refresh dynamic menu text on reopening.
      // Cold reads already start capture; do not queue a duplicate full batch.
      if (value.state.screenRecording && !value.state.capturing) {
        await readState("refresh", () => active);
      }
    }).catch(reason => { if (active && version === revision.current) setError(errorMessage(reason)); });
    return () => { active = false; off(); };
  }, [isMacOS]);
  // A state read fills missing images only. Refresh dynamic labels on the existing layout poll.
  const refreshPreviews = tab === "layout" && config?.settings.enabled && config.state.screenRecording
    && !config.state.capturing && !config.state.error && !config.state.iceRunning;
  useEffect(() => {
    if ((!config?.settings.enabled && !config?.state.capturing && !config?.state.iceRunning) || blocked || drag) return;
    let active = true;
    let timer: number;
    async function poll() {
      if (!active) return;
      if (!document.hidden) await readState(refreshPreviews ? "refresh" : "state", () => active);
      if (active) timer = window.setTimeout(poll, refreshSeconds * 1000);
    }
    timer = window.setTimeout(poll, refreshSeconds * 1000);
    return () => { active = false; window.clearTimeout(timer); };
  }, [config?.settings.enabled, config?.state.capturing, config?.state.iceRunning, blocked, drag, refreshSeconds, refreshPreviews]);
  async function readState(action: "refresh" | "state", active: () => boolean) {
    if (reading.current || operation.current || pointer.current) return;
    reading.current = true;
    const version = revision.current;
    const valid = () => active() && version === revision.current && !pointer.current;
    try {
      const snapshot = await MenuBar.menuBarAction(action);
      if (valid()) {
        updateState(snapshot);
        setReadError("");
      }
    } catch (reason) {
      if (valid()) setReadError(errorMessage(reason));
    } finally { reading.current = false; }
  }
  function updateState(snapshot: MenuBarState) {
    setConfig(old => {
      if (!old) return old;
      const next = reconcileMenuBarState(old.state, snapshot);
      return next === old.state ? old : { ...old, state: next };
    });
  }
  function beginOperation() {
    if (operation.current || dragging.current) return false;
    operation.current = true;
    setError(""); setReadError("");
    revision.current++;
    return true;
  }
  const settings = config?.settings;
  const state = config?.state;
  const notice = error || readError || state?.error;
  const selected = state && currentMenuBarItem(state.items, selection);
  const displayedItems = dragPreview || state?.items;
  const itemGroups = useMemo(() => {
    const search = query.toLocaleLowerCase();
    return sections.map(([id, title]) => ({ id, title, items: displayedItems?.filter(item => item.section === id && `${item.name} ${item.owner}`.toLocaleLowerCase().includes(search)) || [] }));
  }, [displayedItems, query]);
  function capturePositions() {
    positions.current = new Map(Array.from(layout.current?.querySelectorAll<HTMLElement>("[data-menu-id]") || []).map(button => {
      const rect = button.getBoundingClientRect();
      return [Number(button.dataset.menuId), { x: rect.x, y: rect.y }];
    }));
  }
  useLayoutEffect(() => {
    const previous = positions.current;
    positions.current = null;
    const buttons = Array.from(layout.current?.querySelectorAll<HTMLElement>("[data-menu-id]") || []);
    // Capture visual positions before cancelling an interrupted transition.
    buttons.forEach(button => button.getAnimations().forEach(animation => animation.cancel()));
    if (!previous || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const changes = buttons.map(button => ({ button, rect: button.getBoundingClientRect(), old: previous.get(Number(button.dataset.menuId)) }));
    for (const { button, rect, old } of changes) {
      if (old && Number(button.dataset.menuId) !== drag?.id && (Math.abs(old.x - rect.x) > .5 || Math.abs(old.y - rect.y) > .5)) {
        button.animate([{ transform: `translate(${old.x - rect.x}px, ${old.y - rect.y}px)` }, { transform: "translate(0, 0)" }], { duration: 240, easing: "cubic-bezier(.16,1,.3,1)" });
      }
    }
  }, [displayedItems, drag, moving]);
  useEffect(() => () => {
    cancelAnimationFrame(dragFrame.current);
    pointer.current?.ghost?.remove();
  }, []);
  async function run(action: () => Promise<MenuBarState>) {
    if (!beginOperation()) return;
    setBusy(true);
    try { updateState(await action()); }
    catch (reason) { setError(errorMessage(reason)); }
    finally { operation.current = false; setBusy(false); }
  }
  async function reload() {
    if (!beginOperation()) return;
    setBusy(true);
    try {
      const next = await MenuBar.menuBarConfiguration();
      setConfig(next);
      updateState(await MenuBar.menuBarAction("refresh"));
    }
    catch (reason) { setError(errorMessage(reason)); }
    finally { operation.current = false; setBusy(false); }
  }
  async function save(patch: Partial<MenuBarSettings>, color = false): Promise<boolean> {
    if (color && savingColor.current) { queuedColor.current = patch; return true; }
    if (!settings || !beginOperation()) return false;
    savingColor.current = color;
    setBusy(true);
    try {
      let current = settings;
      queuedColor.current = patch;
      while (queuedColor.current) {
        const next = { ...current, ...queuedColor.current };
        queuedColor.current = null;
        await MenuBar.saveMenuBarSettings(next);
        current = next;
        setLocalConfig(old => old && { ...old, settings: next });
        if (queuedColor.current) continue;
        if (!current.enabled) setSelected(null);
        // A color change can arrive while the saved settings are being read back.
        try { updateState(await MenuBar.menuBarAction("state")); }
        catch (reason) { if (!queuedColor.current) setReadError(`${t("设置已保存，刷新菜单栏失败。")}${errorMessage(reason)}`); }
      }
      return true;
    } catch (reason) {
      setError(`${t("无法保存设置。")}${errorMessage(reason)}`);
      return false;
    } finally {
      queuedColor.current = null;
      savingColor.current = false;
      operation.current = false; setBusy(false);
    }
  }
  function toggle(key: keyof MenuBarSettings, label: string, description?: string) {
    return <Row label={t(label)} description={description && t(description)}><Toggle label={t(label)} on={Boolean(settings?.[key])} disabled={blocked} change={() => void save({ [key]: !settings?.[key] })} /></Row>;
  }
  async function move(item: MenuBarItem, section: string, before = 0, atEnd = false) {
    const current = state && currentMenuBarItem(state.items, item);
    if (operation.current || !state || !current || !canMoveToSection(current, section) || item.id === before) { cancelDrag(); return; }
    const neighbor = before ? state.items.find(i => i.id === before && i.section === section) : undefined;
    if (before && !neighbor) { cancelDrag(); return; }
    capturePositions();
    const ghost = pointer.current?.ghost?.getBoundingClientRect();
    if (ghost) positions.current?.set(item.id, { x: ghost.x, y: ghost.y });
    finishDrag(); beginOperation(); setMoving(item.id);
    const previous = state;
    const preview = moveMenuBarItem(previous.items, item, section, before, atEnd);
    setLocalConfig(old => old ? { ...old, state: { ...old.state, items: preview } } : old);
    try {
      const next = await MenuBar.moveMenuBarItem(item.id, item.pid, section, before, neighbor?.pid ?? 0, atEnd);
      capturePositions();
      setConfig(old => old ? { ...old, state: reconcileMenuBarState(old.state, next) } : old);
    } catch (reason) {
      setError(errorMessage(reason));
      capturePositions();
      setLocalConfig(old => old ? { ...old, state: previous } : old);
      try {
        const actual = await MenuBar.menuBarAction("refresh");
        capturePositions();
        setConfig(old => old ? { ...old, state: actual } : old);
      } catch (refreshError) { setError(`${errorMessage(reason)} · ${errorMessage(refreshError)}`); }
    } finally { operation.current = false; setMoving(null); }
  }
  function startPointer(e: ReactPointerEvent<HTMLButtonElement>, item: MenuBarItem) {
    if (!editable || !item.movable || operation.current || e.button !== 0 || !e.isPrimary) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const same = state!.items.filter(i => i.section === item.section);
    const movableLimit = trailingFixedIndex(same);
    const nextIndex = same.findIndex(i => i.id === item.id) + 1;
    pointer.current = { id: e.pointerId, item, x: e.clientX, y: e.clientY, dx: e.clientX - rect.x, dy: e.clientY - rect.y, ghost: null, section: item.section, before: nextIndex < movableLimit ? same[nextIndex]!.id : 0, valid: false };
    layout.current?.setPointerCapture(e.pointerId);
  }
  function trackPointer(e: ReactPointerEvent<HTMLDivElement>) {
    const p = pointer.current;
    if (!p || p.id !== e.pointerId) return;
    const x = e.clientX, y = e.clientY;
    if (!p.ghost && Math.hypot(x - p.x, y - p.y) < 6) return;
    if (!p.ghost) {
      const source = layout.current?.querySelector<HTMLElement>(`[data-menu-id="${p.item.id}"]`);
      if (!source || !state || !currentMenuBarItem(state.items, p.item)) { finishDrag(); return; }
      const rect = source.getBoundingClientRect();
      p.ghost = source.cloneNode(true) as HTMLElement;
      p.ghost.className = "menu-item menu-drag-preview";
      p.ghost.dataset.barTheme = state.barDark ? "dark" : "light";
      p.ghost.removeAttribute("data-menu-id");
      p.ghost.removeAttribute("title");
      p.ghost.setAttribute("aria-hidden", "true");
      p.ghost.tabIndex = -1;
      Object.assign(p.ghost.style, { width: `${rect.width}px`, height: `${rect.height}px`, transform: `translate3d(${x - p.dx}px, ${y - p.dy}px, 0)` });
      document.body.append(p.ghost);
      revision.current++; dragging.current = true; setDrag(p.item); setSelected(p.item);
    }
    e.preventDefault();
    cancelAnimationFrame(dragFrame.current);
    dragFrame.current = requestAnimationFrame(() => updatePointer(x, y));
  }
  function updatePointer(x: number, y: number) {
    const p = pointer.current;
    if (!p?.ghost) return;
    p.ghost.style.transform = `translate3d(${x - p.dx}px, ${y - p.dy}px, 0)`;
    const strip = document.elementFromPoint(x, y)?.closest<HTMLElement>(".menu-strip");
    p.valid = Boolean(strip && layout.current?.contains(strip));
    if (!p.valid || !strip) return;
    const section = strip.dataset.section!;
    if (!canMoveToSection(p.item, section)) { p.valid = false; return; }
    const origin = strip.getBoundingClientRect();
    // Hit-test resting slots, not their animated transforms, to avoid oscillation.
    const slots = Array.from(strip.querySelectorAll<HTMLElement>("[data-menu-id]"));
    let movableEnd = slots.length;
    while (movableEnd > 0 && slots[movableEnd - 1]!.dataset.fixed) movableEnd--;
    const movableSlots = slots.slice(0, movableEnd);
    const own = movableSlots.find(button => Number(button.dataset.menuId) === p.item.id);
    if (own && x >= origin.x + own.offsetLeft && x <= origin.x + own.offsetLeft + own.offsetWidth && y >= origin.y + own.offsetTop && y <= origin.y + own.offsetTop + own.offsetHeight) return;
    const target = movableSlots.find(button => Number(button.dataset.menuId) !== p.item.id && (y < origin.y + button.offsetTop || (y <= origin.y + button.offsetTop + button.offsetHeight && x < origin.x + button.offsetLeft + button.offsetWidth / 2)));
    const before = Number(target?.dataset.menuId) || 0;
    if (section === p.section && before === p.before) return;
    p.section = section; p.before = before;
    capturePositions();
    setDragPreview(moveMenuBarItem(state!.items, p.item, section, before, !before));
  }
  function finishDrag() {
    cancelAnimationFrame(dragFrame.current);
    const p = pointer.current;
    pointer.current = null;
    if (p && layout.current?.hasPointerCapture(p.id)) layout.current.releasePointerCapture(p.id);
    p?.ghost?.remove();
    dragging.current = false;
    setDrag(null); setDragPreview(null);
  }
  function cancelDrag() {
    if (!pointer.current?.ghost) { finishDrag(); return; }
    capturePositions();
    const p = pointer.current, rect = p?.ghost?.getBoundingClientRect();
    if (p && rect) positions.current?.set(p.item.id, { x: rect.x, y: rect.y });
    finishDrag();
  }
  function endPointer(e: ReactPointerEvent<HTMLDivElement>) {
    const p = pointer.current;
    if (!p || p.id !== e.pointerId) return;
    cancelAnimationFrame(dragFrame.current);
    updatePointer(e.clientX, e.clientY);
    const preview = moveMenuBarItem(state!.items, p.item, p.section, p.before, !p.before);
    const changed = preview.some((item, index) => item.id !== state!.items[index]?.id || item.section !== state!.items[index]?.section);
    if (p.ghost && p.valid && changed) void move(p.item, p.section, p.before, !p.before);
    else cancelDrag();
  }
  function appearance(a: Appearance) {
    const update = (patch: Partial<Appearance>) => void save({ [settings?.dynamic ? theme : "light"]: { ...a, ...patch } }, patch.color !== undefined);
    return <div className="settings-card">
      <Row label={t("色调")}><Options label={t("色调")} value={a.tint} disabled={blocked} choices={[["none", t("无")], ["solid", t("纯色")], ["gradient", t("渐变")]]} change={tint => update({ tint })} /></Row>
      {a.tint !== "none" && <Row label={t("颜色")}><input className="menu-color" type="color" aria-label={t("颜色")} value={a.color} disabled={blocked && !savingColor.current} onChange={e => update({ color: e.target.value })} /></Row>}
      <Row label={t("阴影")}><Toggle label={t("阴影")} on={a.shadow} disabled={blocked} change={() => update({ shadow: !a.shadow })} /></Row>
      <Row label={t("边框")}><Toggle label={t("边框")} on={a.border} disabled={blocked} change={() => update({ border: !a.border })} /></Row>
      <Row label={t("菜单栏形状")}><Options label={t("菜单栏形状")} value={a.shape} disabled={blocked} choices={[["none", t("无")], ["rounded", t("圆角")], ["split", t("分段")]]} change={shape => update({ shape })} /></Row>
    </div>;
  }
  if (!isMacOS) return <div className="empty-state"><h2>{t("菜单栏管理仅支持 macOS")}</h2><p>{t("系统监控与托盘读数仍可正常使用。")}</p></div>;
  if (!config) return <div className="empty-state"><h2>{t("读取菜单栏")}</h2><p role={error ? "alert" : "status"}>{error || t("正在读取本机偏好…")}</p>{error && <ActionButton blocked={blocked} className="secondary-button" onClick={() => void reload()}>{t("重试")}</ActionButton>}</div>;
  const editable = Boolean(settings?.enabled && state?.accessibility && !state.iceRunning);
  return <div className="menu-manager" aria-busy={blocked}>
    <div className="settings-card menu-enable"><Row label={t("启用菜单栏管理")} description={settings?.enabled ? t("将不常用图标收进隐藏分区，点击菜单栏箭头随时展开。") : t("开启后可拖动图标、调整分区和修改下方设置。") }><span className="menu-enable-state">{settings?.enabled ? t("已启用") : t("未开启")}</span><Toggle label={t("启用菜单栏管理")} on={Boolean(settings?.enabled)} disabled={blocked} change={() => void save({ enabled: !settings?.enabled })} /></Row></div>
    {state?.iceRunning && <div className="notice">{t("请先退出 Ice，避免两个菜单栏管理器同时运行。")}</div>}
    {notice && <div className="notice error" role="alert">{notice}</div>}
    <fieldset className="menu-controls" disabled={!settings?.enabled} inert={!settings?.enabled} aria-label={t("菜单栏管理")}>
    <div className="menu-toolbar">
      <div className="segmented menu-tabs" role="tablist" aria-label={t("菜单栏管理")}>{tabs.map(([id, label]) => <button key={id} id={`menu-tab-${id}`} tabIndex={tab === id ? 0 : -1} onKeyDown={e => { if (["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) { e.preventDefault(); const index=tabs.findIndex(([key])=>key===id); const next=e.key==="Home"?0:e.key==="End"?tabs.length-1:(index+(e.key==="ArrowRight"?1:tabs.length-1))%tabs.length; setTab(tabs[next]![0]); document.getElementById(`menu-tab-${tabs[next]![0]}`)?.focus(); } }} role="tab" aria-selected={tab === id} aria-controls="menu-tab-panel" className={tab === id ? "selected" : ""} onClick={() => setTab(id)}>{t(label)}</button>)}</div>
      <ActionButton blocked={blocked} type="button" className="secondary-button" onClick={() => void reload()}><span dangerouslySetInnerHTML={{ __html: icon("refresh") }} />{t("刷新")}</ActionButton>
    </div>
    <div id="menu-tab-panel" role="tabpanel" aria-labelledby={`menu-tab-${tab}`}>
      {tab === "layout" && <div className="menu-layout" ref={layout} onPointerMove={trackPointer} onPointerUp={endPointer} onPointerCancel={cancelDrag} onLostPointerCapture={() => { if (pointer.current) cancelDrag(); }} onPointerDown={e => { if (!(e.target as Element).closest("button, input, label")) setSelected(null); }}>
        <div className="menu-layout-actions"><label className="menu-search"><span dangerouslySetInnerHTML={{ __html: icon("search") }} /><input aria-label={t("搜索菜单栏图标")} placeholder={t("搜索菜单栏图标")} value={query} onChange={e => setQuery(e.target.value)} /></label>
          <ActionButton blocked={blocked} className="secondary-button" disabled={!settings?.enabled} onClick={() => void run(() => MenuBar.menuBarAction(state?.expanded ? "collapse" : (settings?.alwaysHidden ? "all" : "expand")))}>{state?.expanded ? t("收起") : (settings?.alwaysHidden ? t("显示全部分区") : t("展开"))}</ActionButton>
          <ActionButton blocked={blocked} className="secondary-button" disabled={!settings?.enabled || !(state?.screenRecording || state?.items.some(item => item.image))} onClick={() => void run(() => MenuBar.menuBarAction("panel"))}>{t("打开展开栏")}</ActionButton>
          <ActionButton blocked={blocked} className="secondary-button" aria-label={t("搜索菜单栏图标")} title={t("搜索菜单栏图标")} disabled={!settings?.enabled || !(state?.screenRecording || state?.items.some(item => item.image))} onClick={() => void run(() => MenuBar.menuBarAction("search"))}><span dangerouslySetInnerHTML={{ __html: icon("search") }} /></ActionButton>
        </div>
        {!state?.accessibility && <div className="menu-help"><p>{t("需要辅助功能权限以操作菜单栏图标。")}</p><ActionButton blocked={blocked} className="secondary-button" onClick={() => void run(() => MenuBar.menuBarPermission("accessibility"))}>{t("打开辅助功能设置")}</ActionButton><p>{t("如果系统开关已开启但仍无法拖动，请退出 RockshinOps，在辅助功能列表中移除旧条目，重新添加当前安装的 RockshinOps 并开启权限，再打开应用。本地临时签名版本更新后可能需要重新授权。")}</p></div>}
        {!state?.screenRecording && <p className="menu-help">{t("授权屏幕录制后可显示真实图标；当前显示应用名称。")}</p>}
        {settings?.enabled && state?.agentLayout && <p className="menu-help">{t("在「可见」区拖动可调整顶部菜单栏顺序。在隐藏分区拖动可调整展开栏顺序。")}</p>}
        {itemGroups.filter(({ id }) => id !== "alwaysHidden" || settings?.alwaysHidden).map(({ id, title, items }) => {
          const fixedStart = trailingFixedIndex(items);
          return <section className="menu-section" key={id} aria-labelledby={`section-${id}`}><div className="menu-section-heading"><h2 id={`section-${id}`}>{t(title)}<span>{items.length}</span></h2>{selected && selected.movable && !selected.toggle && <ActionButton blocked={blocked} className="secondary-button" disabled={!editable || selected.section === id} onClick={() => move(selected, id)}>{t("移到此分区")}</ActionButton>}</div>
            <div className="menu-strip" data-section={id} data-bar-theme={state?.barDark ? "dark" : "light"}>
              {items.length ? items.map((item, index) => {
                const label = item.owner === item.name ? item.name : `${item.owner} · ${item.name}`;
                return <Fragment key={item.id}>{fixedStart > 0 && index === fixedStart && <span className="menu-fixed-divider" aria-hidden="true" />}<button type="button" data-menu-id={item.id} data-section={id} data-movable={editable && item.movable || undefined} data-toggle={item.toggle || undefined} data-fixed={!item.movable || undefined} className={`menu-item${!item.movable ? " fixed" : ""}${selected?.id === item.id ? " selected" : ""}${drag?.id === item.id ? " dragging" : ""}${moving === item.id ? " moving" : ""}`} aria-pressed={selected?.id === item.id} aria-label={item.name} title={item.toggle ? t("展开按钮只能在可见区内移动。") : item.movable ? label : `${label} · ${t("系统固定位置")}`} onKeyDown={e => { delete e.currentTarget.dataset.pointerSelected; }} onBlur={e => { delete e.currentTarget.dataset.pointerSelected; }} onPointerDown={e => { if (e.button === 0) { e.currentTarget.dataset.pointerSelected = "true"; e.currentTarget.focus({ preventScroll: true }); setSelected(selected?.id === item.id ? null : item); startPointer(e, item); } }} onClick={e => { if (e.detail === 0) setSelected(selected?.id === item.id ? null : item); }}>{!state?.screenRecording && !item.image ? <span>{item.name}</span> : <MenuBarIcon pending={Boolean(state?.capturing)} image={item.image} name={item.name} size={id === "visible" ? 20 : 24} />}</button></Fragment>;
              }) : <span className="menu-empty">{query ? t("没有匹配图标") : t("此分区没有图标")}</span>}
            </div>
          </section>;
        })}
        {settings?.enabled && <div className="menu-selection">{selected ? <><span className="menu-selection-name">{selected.name}{selected.owner !== selected.name && <span>{selected.owner}</span>}</span>{!selected.movable && <span className="menu-fixed-note">{t("系统固定位置")}</span>}{selected.toggle ? <span className="menu-fixed-note">{t("仅可左右移动")}</span> : <ActionButton blocked={blocked} className="secondary-button" disabled={!editable} onClick={() => void run(() => MenuBar.activateMenuBarItem(selected.id, selected.pid))}>{t("打开图标菜单")}</ActionButton>}{selected.movable && (["previous", "next"] as const).map(direction => { const same = state!.items.filter(i => i.section === selected.section); const movableLimit = trailingFixedIndex(same); const index = same.findIndex(i => i.id === selected.id); const target = direction === "previous" ? same[index - 1] : (index + 2 < movableLimit ? same[index + 2] : undefined); return <ActionButton blocked={blocked} key={direction} className="secondary-button" disabled={!editable || (direction === "previous" ? index <= 0 : index >= movableLimit - 1)} onClick={() => move(selected, selected.section, target?.id || 0, direction === "next" && !target)}>{direction === "previous" ? t("向左移动") : t("向右移动")}</ActionButton>; })}<button className="menu-clear" onClick={() => setSelected(null)}>{t("取消选择")}</button></> : <span className="menu-selection-hint">{t("点击图标选择，拖动调整位置")}</span>}</div>}
      </div>}
      {tab === "general" && <div className="settings-card">
        {toggle("usePanel", "使用独立展开栏", "在菜单栏下方显示隐藏图标，适合带刘海的显示器。")}
        {toggle("showOnHover", "悬停时展开", "将指针停在菜单栏箭头上自动展开隐藏图标。")}
        <Row label={t("单个图标停留时长")} description={t("临时显示的图标至少保留此时长（5–60 秒）；菜单打开期间不会收回。") }><DelayInput label={t("单个图标停留时长")} value={config.settings.temporaryRevealSeconds} min={5} max={60} disabled={blocked} change={value => save({ temporaryRevealSeconds: value })} /><span>{t("秒")}</span></Row>
        <Row label={t("自动收起延迟")} description={t("设为 0 表示不自动收起；菜单打开或正在拖动时不会收起。")}><DelayInput label={t("自动收起延迟")} value={config.settings.rehideDelay} max={300} disabled={blocked} change={value => save({ rehideDelay: value })} /><span>{t("秒")}</span></Row>
      </div>}
      {tab === "appearance" && <div className="menu-appearance"><div className="settings-card">{toggle("dynamic", "跟随系统外观", "为系统浅色和深色菜单栏分别配置外观。")}</div>{settings?.dynamic && <Options label={t("编辑外观")} value={theme} choices={[["light", t("浅色")], ["dark", t("深色")]]} disabled={blocked} change={value => setTheme(value as "light" | "dark")} />}{settings && appearance(settings[settings.dynamic ? theme : "light"])}<p className="settings-note">{t("外观应用到系统菜单栏，不影响图标点击；全屏与自动隐藏行为以 macOS 为准。")}</p></div>}
      {tab === "hotkeys" && <div className="settings-card">{([["toggleHotkey", "展开或收起隐藏图标"], ["searchHotkey", "搜索菜单栏图标"], ["panelHotkey", "打开展开栏"], ["menusHotkey", "切换应用菜单"]] as const).map(([key, label]) => <Row key={key} label={t(label)}><Hotkey label={t(label)} value={settings?.[key] || ""} disabled={blocked} change={value => void save({ [key]: value })} /></Row>)}</div>}
      {tab === "advanced" && <div className="menu-advanced"><div className="settings-card">
        {toggle("alwaysHidden", "启用始终隐藏分区", "普通展开不显示此分区；使用显示全部分区访问。")}
        {toggle("showAllOnDrag", "Command 拖动时显示全部分区")}
        <Row label={t("分隔符样式")}><Options label={t("分隔符样式")} value={settings?.divider || "line"} disabled={blocked} choices={[["none", t("无")], ["line", t("线条")], ["dot", t("圆点")]]} change={divider => void save({ divider })} /></Row>
        {toggle("hideAppMenus", "展开时隐藏应用菜单", "展开时暂时切换到 RockshinOps 的空菜单，收起后恢复原应用。")}
        {toggle("secondaryMenu", "空白区域右键菜单", "在系统菜单栏空白处右键打开分区操作。")}
        <Row label={t("悬停延迟")}><DelayInput label={t("悬停延迟")} value={config.settings.hoverDelay} max={5} step={0.1} disabled={blocked} change={value => save({ hoverDelay: value })} /><span>{t("秒")}</span></Row>
      </div></div>}
    </div>
    <section className="settings-group menu-permissions" aria-labelledby="menu-permissions">
      <h2 id="menu-permissions">{t("权限")}</h2>
      <div className="settings-card">
        {([["accessibility", "辅助功能", "允许移动和打开其他应用的菜单栏图标。"], ["screenRecording", "屏幕录制", "仅捕获菜单栏图标窗口，用于布局预览与展开栏。"]] as const).map(([key, label, description]) => (
          <Row key={key} label={t(label)} description={t(description)} lead={<span className={`content-icon ${key}`} aria-hidden="true" dangerouslySetInnerHTML={{ __html: icon(key) }} />}>
            {state?.[key] ? <span className="menu-granted"><span dangerouslySetInnerHTML={{ __html: icon("check") }} />{t("已授权")}</span> : (
              <ActionButton blocked={blocked} className="menu-grant" onClick={() => void run(() => {
                if (key === "screenRecording") setRequestedScreenRecording(true);
                return MenuBar.menuBarPermission(key);
              })}>{t("授权")}<span dangerouslySetInnerHTML={{ __html: icon("chevron") }} /></ActionButton>
            )}
          </Row>
        ))}
      </div>
      {!state?.accessibility && <p className="settings-note">{t("开启辅助功能后点击刷新。")}</p>}
      {(!state?.screenRecording || requestedScreenRecording) && <p className="settings-note">{t("首次在系统设置中开启屏幕录制后，请退出并重新打开 RockshinOps。")}</p>}
    </section>
    </fieldset>
  </div>;
});
