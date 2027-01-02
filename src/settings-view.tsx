import { useEffect, useRef, useState, useSyncExternalStore, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import type { BatteryCareState } from "./battery-care";
import { icon } from "./icons";
import type { Language } from "./i18n";
import {
  batteryMenuHint,
  chargeManagementSwitch,
  menuBarChoices,
  preferencesStore,
  type AlertKind,
  type PreferencesState,
  type PreferencesStore,
} from "./preferences-store";
import { ScreenshotGroup } from "./screenshot-settings";
import { Group, Row, Switch } from "./settings-controls";
import { alertRules as rules } from "../rockshinops.json";

function BatteryIconSettings({ settings, store }: { settings: PreferencesState["draft"]["batteryIcon"]; store: PreferencesStore }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const controlRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const styles = [
    ["none", t("不要显示")], ["rockshin", t("RockshinOps 图标")], ["status", t("RockshinOps 状态")],
    ["macos", t("macOS 原生")], ["color", t("macOS 彩色")], ["ios", t("iOS 原生")],
  ] as const;
  const glyph = (name: string) => <span className="battery-setting-icon" aria-hidden="true" dangerouslySetInnerHTML={{ __html: icon(name) }} />;

  useEffect(() => {
    if (!open) return;
    menuRef.current?.scrollIntoView({ block: "nearest" });
    const options = Array.from(menuRef.current?.querySelectorAll<HTMLButtonElement>("[role=option]") ?? []);
    (options.find(option => option.getAttribute("aria-selected") === "true") ?? options[0])?.focus();
    const onPointerDown = (event: MouseEvent) => {
      if (!controlRef.current?.contains(event.target as Node)) setOpen(false);
    };
    const onFocusIn = (event: FocusEvent) => {
      if (!controlRef.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("focusin", onFocusIn);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("focusin", onFocusIn);
    };
  }, [open]);

  const close = (refocus = false) => {
    setOpen(false);
    if (refocus) triggerRef.current?.focus();
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Tab") { close(); return; }
    if (event.key === "Escape") { event.preventDefault(); close(true); return; }
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    event.preventDefault();
    if (!open) { setOpen(true); return; }
    const options = Array.from(menuRef.current?.querySelectorAll<HTMLButtonElement>("[role=option]") ?? []);
    const index = options.indexOf(document.activeElement as HTMLButtonElement);
    const next = event.key === "Home" ? 0 : event.key === "End" ? options.length - 1 : (index + (event.key === "ArrowDown" ? 1 : -1) + options.length) % options.length;
    options[next]?.focus();
  };

  return <>
    <Row id="battery-percent-label" label={t("显示百分比")} lead={glyph("percent")}>
      <Switch on={settings.showPercent} labelledBy="battery-percent-label" action="toggle-battery-percent" onClick={() => { void store.setBatteryIcon({ showPercent: !settings.showPercent }); }} />
    </Row>
    <Row id="battery-color-label" label={t("低电量模式颜色")} description={t("开启系统低电量模式时显示黄色。")} lead={glyph("palette")}>
      <Switch on={settings.lowPowerColor} labelledBy="battery-color-label" action="toggle-low-power-color" onClick={() => { void store.setBatteryIcon({ lowPowerColor: !settings.lowPowerColor }); }} />
    </Row>
    <Row id="battery-style-label" label={t("图标样式")} lead={glyph("frame")}>
      <div className="sort-control" ref={controlRef} onKeyDown={onKeyDown}>
        <button
          ref={triggerRef}
          type="button"
          id="battery-style-trigger"
          role="combobox"
          aria-labelledby="battery-style-label"
          aria-haspopup="listbox"
          aria-controls="battery-style-options"
          aria-expanded={open}
          onClick={() => { if (open) close(true); else setOpen(true); }}
        >
          {styles.find(([key]) => key === settings.style)?.[1]}<span dangerouslySetInnerHTML={{ __html: icon("down") }} />
        </button>
        <div ref={menuRef} id="battery-style-options" className="sort-menu" role="listbox" aria-labelledby="battery-style-label" hidden={!open}>
          {styles.map(([key, label]) => <button
            key={key}
            type="button"
            role="option"
            tabIndex={-1}
            aria-selected={key === settings.style}
            value={key}
            onClick={() => { close(true); void store.setBatteryIcon({ style: key }); }}
          >
            <span dangerouslySetInnerHTML={{ __html: key === settings.style ? icon("check") : "" }} />{label}
          </button>)}
        </div>
      </div>
    </Row>
  </>;
}

function ChargeStatus({ prefs, care }: { prefs: PreferencesState; care: BatteryCareState }) {
  const { t } = useTranslation();
  const { managed, switching } = chargeManagementSwitch(prefs, care.chargeBusy);
  if (!prefs.preferences) return t("暂不可用");
  if (switching) return t("正在保存…");
  if (!managed) return t("未开启");
  const policy = care.care;
  if (care.careReadError || policy?.error || policy?.conflict) return t("上限暂不可用");
  if (!policy?.managementEnabled) return t("已启用");
  if (policy.topUpFrom) return t("临时充满中");
  if (policy.temporary) return t("系统已暂停限充");
  if (!policy.limit) return t("上限暂不可用");
  return t(policy.pending ? "上限 {{limit}}% 待确认" : "已开启 · 上限 {{limit}}%", { limit: policy.limit });
}

export function SettingsView({
  store = preferencesStore,
  care = {},
  version,
  localUpdates,
  isMacOS,
  hasClipboardHistory,
  hasBattery,
  hasPowerReading,
  onOpenChargeSettings,
  onCheckUpdates,
}: {
  store?: PreferencesStore;
  care?: BatteryCareState;
  version: string;
  localUpdates: boolean;
  isMacOS: boolean;
  hasClipboardHistory: boolean;
  hasBattery: boolean;
  hasPowerReading: boolean;
  onOpenChargeSettings?: () => void;
  onCheckUpdates?: () => void;
}) {
  const { t } = useTranslation();
  const state = useSyncExternalStore(store.subscribe, store.get, store.get);
  if (!state.preferences) return <div className="empty-state"><h2>{t("读取设置")}</h2><p>{state.preferencesError || t("正在读取本机偏好…")}</p>{state.preferencesError && <button type="button" className="secondary-button" data-action="load-settings" onClick={() => { void store.load(); }}>{t("重试")}</button>}</div>;
  const batteryEnabled = isMacOS && state.draft.menuBarItems.includes("battery");
  const hasBatteryControls = isMacOS && hasBattery;
  const managed = !!state.preferences.chargeManagement;
  const batteryHidden = batteryEnabled && state.draft.batteryIcon.style === "none" && !state.draft.batteryIcon.showPercent;
  const languages = [["system", t("跟随系统")], ["zh", "中文"], ["en", "English"]] as const;
  return <div className="settings-page">
    {state.preferencesError && <div className="notice error" role="alert">{state.preferencesError}</div>}
    <div className="settings-column">
    <Group id="menu-bar-title" title={t("菜单栏")} note={`${t("关闭窗口后菜单栏仍会持续更新。")}${t("全部关闭时仅保留 RockshinOps 图标。显示项目越多，占用的菜单栏空间越宽。")}`}>
      <div className="tray-preview" aria-hidden="true">{state.draft.menuBarItems.length && state.trayPreview?.image ? <img src={state.trayPreview.image} alt="" /> : <><span className="tray-icon" dangerouslySetInnerHTML={{ __html: icon("disk") }} />{state.draft.menuBarItems.length && !(batteryHidden && state.draft.menuBarItems.length === 1) ? <span className="tray-text">{state.trayPreview?.text}</span> : <span className="tray-empty">{t("只显示图标")}</span>}</>}</div>
      {menuBarChoices.map(([id, title, description]) => <Row key={id} id={`setting-label-${id}`} label={t(title)} description={isMacOS && id === "battery" ? batteryMenuHint(managed, batteryHidden) : t(description)} lead={<span className={`content-icon ${id === "battery" ? "energy" : id}`} dangerouslySetInnerHTML={{ __html: icon(id) }} />}><Switch on={state.draft.menuBarItems.includes(id)} labelledBy={`setting-label-${id}`} metric={id} onClick={() => { void store.toggleMenuBarMetric(id); }} /></Row>)}
      {batteryEnabled && <BatteryIconSettings settings={state.draft.batteryIcon} store={store} />}
    </Group>
    {isMacOS && <ScreenshotGroup />}
    <Group id="sidebar-tools-title" title={t("在侧栏显示")}>
      <Row id="sidebar-calculator-label" label={t("计算器")} lead={<span className="content-icon calculator" aria-hidden="true" dangerouslySetInnerHTML={{ __html: icon("calculator") }} />}><Switch on={state.draft.sidebarTools.calculator} labelledBy="sidebar-calculator-label" action="toggle-sidebar-calculator" onClick={() => { void store.toggleSidebarTool("calculator"); }} /></Row>
      {hasClipboardHistory && <Row id="sidebar-clipboard-label" label={t("剪贴板")} lead={<span className="content-icon clipboard" aria-hidden="true" dangerouslySetInnerHTML={{ __html: icon("clipboard") }} />}><Switch on={state.draft.sidebarTools.clipboard} labelledBy="sidebar-clipboard-label" action="toggle-sidebar-clipboard" onClick={() => { void store.toggleSidebarTool("clipboard"); }} /></Row>}
    </Group>
    </div>
    <div className="settings-column">
    <Group id="general-title" title={t("通用")}>
      <Row id="startup-label" label={t("开机自启动")} description={t("登录电脑后自动在菜单栏运行 RockshinOps。安装后首次打开时默认开启。")}><Switch on={state.startup?.enabled ?? false} labelledBy="startup-label" action="toggle-startup" disabled={state.startupBusy || !state.startup?.available} onClick={() => { void store.toggleStartup(); }} /></Row>
      {(state.startupError || state.startup?.error) && <div className="notice error" role="alert">{state.startupError || state.startup?.error}{state.startupError && <button type="button" className="secondary-button" data-action="load-startup" onClick={() => { void store.loadStartup(); }}>{t("重试")}</button>}</div>}
      {!state.startup && !state.startupError && <p className="settings-note" role="status">{t("正在读取本机偏好…")}</p>}
      {hasBatteryControls && <button type="button" className="settings-row settings-link" data-action="open-charge-settings" title={t("前往「能耗」中的「电源管理」")} onClick={onOpenChargeSettings}>
        <span className="setting-label">{t("充电管理")}</span>
        <span className="setting-control setting-value"><ChargeStatus prefs={state} care={care} /><span aria-hidden="true" dangerouslySetInnerHTML={{ __html: icon("chevron") }} /></span>
      </button>}
      <Row id="language-label" label={t("显示语言")} description={t("默认跟随系统语言；不支持的语言使用英文。")}>
        <div className="segmented" role="radiogroup" aria-labelledby="language-label">{languages.map(([id, label]) => <label key={id}><input type="radio" name="language" value={id} checked={state.draft.language === id} onChange={() => { void store.setLanguage(id as Language); }} /><span>{label}</span></label>)}</div>
      </Row>
    </Group>
    <AlertSettings alerts={state.draft.alerts} error={state.alertError} hasPowerReading={hasPowerReading} showBatteryAlerts={hasBatteryControls} managed={state.preferences.chargeManagement} onToggle={kind => { void store.toggleAlert(kind); }} />
    <Group id="updates-title" title={t("软件更新")}>
      <Row id="version-label" label={t("版本")} description={t(localUpdates ? "本机签名版请运行 bun run upgrade:local 更新。" : "启动后自动检查更新，默认确认后安装。系统软件包请通过包管理器更新。")}>
        <span className="setting-value">{version || "—"}</span>
        <button type="button" className="secondary-button" data-action="check-updates" onClick={onCheckUpdates}>{t("检查更新…")}</button>
      </Row>
      {isMacOS && <Row id="update-proxy-label" label={t("更新时使用系统代理")} description={t("使用 macOS 网络设置中的代理连接更新服务器。")}><Switch on={state.draft.updateUseSystemProxy} labelledBy="update-proxy-label" action="toggle-update-proxy" onClick={() => { void store.toggleUpdateProxy(); }} /></Row>}
    </Group>
    </div>
  </div>;
}

export function AlertSettings({
  alerts,
  error,
  hasPowerReading,
  showBatteryAlerts,
  managed,
  onToggle,
}: {
  alerts: PreferencesState["draft"]["alerts"];
  error: string;
  hasPowerReading: boolean;
  showBatteryAlerts: boolean;
  managed: boolean | undefined;
  onToggle?: (kind: AlertKind) => void;
}) {
  const { t } = useTranslation();
  return <Group id="alerts-title" title={t("静默提醒")} note={t("关闭窗口后仍会监控。异常指标恢复正常 {{seconds}} 秒后，才会再次提醒。", { seconds: rules.recoverySeconds })}>
    <Row id="alert-cpu-label" label={t("进程持续占用 CPU")} description={t("同一进程占用单核至少 {{percent}}%，持续 {{seconds}} 秒。", { percent: rules.cpuPercent, seconds: rules.cpuSeconds })}>
      <Switch on={alerts.cpu} labelledBy="alert-cpu-label" action="toggle-alert-cpu" onClick={() => onToggle?.("cpu")} />
    </Row>
    <Row id="alert-disk-label" label={t("磁盘可用空间不足")} description={t("当前用户可写空间低于 {{gb}} GB，持续 {{seconds}} 秒。", { gb: rules.diskGB, seconds: rules.diskSeconds })}>
      <Switch on={alerts.disk} labelledBy="alert-disk-label" action="toggle-alert-disk" onClick={() => onToggle?.("disk")} />
    </Row>
    <Row id="alert-power-label" label={t("电池耗电过快")} description={hasPowerReading ? t("使用电池时，放电功率至少 {{watts}} W，持续 {{seconds}} 秒。", { watts: rules.powerWatts, seconds: rules.powerSeconds }) : t("当前无法读取电池放电功率，暂不提醒。")}>
      <Switch on={alerts.power} labelledBy="alert-power-label" action="toggle-alert-power" disabled={!hasPowerReading && !alerts.power} onClick={() => onToggle?.("power")} />
    </Row>
    {showBatteryAlerts && <>
      <Row id="alert-charged-label" label={t(managed ? "达到上限或充满时提醒" : "充满时提醒")}>
        <Switch on={alerts.charged} labelledBy="alert-charged-label" action="toggle-alert-charged" disabled={managed === undefined} onClick={() => onToggle?.("charged")} />
      </Row>
      <Row id="alert-batteryHeat-label" label={t("电池温度偏高")} description={t("电池温度至少 {{temp}}°C，持续 {{seconds}} 秒。仅提醒，不会停止充电。", { temp: rules.batteryCelsius, seconds: rules.batterySeconds })}>
        <Switch on={alerts.batteryHeat} labelledBy="alert-batteryHeat-label" action="toggle-alert-batteryHeat" disabled={managed === undefined} onClick={() => onToggle?.("batteryHeat")} />
      </Row>
    </>}
    {error && <div className="notice error" role="alert">{error === "denied" ? t("上次通知被拒绝。请在系统设置中允许 RockshinOps 发送通知。") : error === "unavailable" ? t("无法读取通知状态。") : t("上次提醒发送失败，请检查系统通知设置。")}</div>}
  </Group>;
}
