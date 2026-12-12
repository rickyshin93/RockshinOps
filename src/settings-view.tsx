import { useTranslation } from "react-i18next";
import { icon } from "./icons";
import { menuBarChoices, type SettingsState } from "./settings";
import type { Language } from "./i18n";
import { Group, Row, Switch } from "./settings-controls";
import { alertRules as rules } from "../rockshinops.json";

export function SettingsView({ state, version, localUpdates, onLanguage, isMacOS, hasClipboardHistory, hasPowerReading }: { state: SettingsState; version: string; localUpdates: boolean; onLanguage: (language: Language) => void; isMacOS: boolean; hasClipboardHistory: boolean; hasPowerReading: boolean }) {
  const { t } = useTranslation();
  if (!state.preferences) return <div className="empty-state"><h2>{t("读取设置")}</h2><p>{state.preferencesError || t("正在读取本机偏好…")}</p>{state.preferencesError && <button className="secondary-button" data-action="load-settings">{t("重试")}</button>}</div>;
  const languages = [["system", t("跟随系统")], ["zh", "中文"], ["en", "English"]] as const;
  return <div className="settings-page">
    {state.preferencesError && <div className="notice error" role="alert">{state.preferencesError}</div>}
    <div className="settings-column">
    <Group id="menu-bar-title" title={t("菜单栏")} note={`${t("关闭窗口后菜单栏仍会持续更新。")}${t("全部关闭时仅保留 RockshinOps 图标。显示项目越多，占用的菜单栏空间越宽。")}`}>
      <div className="tray-preview" aria-hidden="true">{state.menuBarDraft.length && state.trayPreview?.image ? <img src={state.trayPreview.image} alt="" /> : <><span className="tray-icon" dangerouslySetInnerHTML={{ __html: icon("disk") }} />{state.menuBarDraft.length ? <span className="tray-text">{state.trayPreview?.text}</span> : <span className="tray-empty">{t("只显示图标")}</span>}</>}</div>
      {menuBarChoices.map(([id, title, description]) => <Row key={id} id={`setting-label-${id}`} label={t(title)} description={t(description)} lead={<span className={`content-icon ${id === "battery" ? "energy" : id}`} dangerouslySetInnerHTML={{ __html: icon(id) }} />}><Switch on={state.menuBarDraft.includes(id)} labelledBy={`setting-label-${id}`} metric={id} /></Row>)}
    </Group>
    <Group id="sidebar-tools-title" title={t("在侧栏显示")}>
      <Row id="sidebar-calculator-label" label={t("计算器")} lead={<span className="content-icon calculator" aria-hidden="true" dangerouslySetInnerHTML={{ __html: icon("calculator") }} />}><Switch on={state.sidebarToolsDraft.calculator} labelledBy="sidebar-calculator-label" action="toggle-sidebar-calculator" /></Row>
      {hasClipboardHistory && <Row id="sidebar-clipboard-label" label={t("剪贴板")} lead={<span className="content-icon clipboard" aria-hidden="true" dangerouslySetInnerHTML={{ __html: icon("clipboard") }} />}><Switch on={state.sidebarToolsDraft.clipboard} labelledBy="sidebar-clipboard-label" action="toggle-sidebar-clipboard" /></Row>}
    </Group>
    </div>
    <div className="settings-column">
    <Group id="general-title" title={t("通用")}>
      <Row id="startup-label" label={t("开机自启动")} description={t("登录电脑后自动在菜单栏运行 RockshinOps。安装后首次打开时默认开启。")}><Switch on={state.startup?.enabled ?? false} labelledBy="startup-label" action="toggle-startup" disabled={state.startupBusy || !state.startup?.available} /></Row>
      {(state.startupError || state.startup?.error) && <div className="notice error" role="alert">{state.startupError || state.startup?.error}{state.startupError && <button type="button" className="secondary-button" data-action="load-startup">{t("重试")}</button>}</div>}
      {!state.startup && !state.startupError && <p className="settings-note" role="status">{t("正在读取本机偏好…")}</p>}
      {isMacOS && <Row id="hide-dock-label" label={t("关闭时隐藏程序坞图标")} description={t("关闭窗口时隐藏 RockshinOps 的程序坞图标，菜单栏仍会保留。重新打开窗口时恢复图标。")}><Switch on={state.hideDockDraft} labelledBy="hide-dock-label" action="toggle-hide-dock" /></Row>}
      <Row id="language-label" label={t("显示语言")} description={t("默认跟随系统语言；不支持的语言使用英文。")}>
        <div className="segmented" role="radiogroup" aria-labelledby="language-label">{languages.map(([id, label]) => <label key={id}><input type="radio" name="language" value={id} checked={state.languageDraft === id} onChange={() => onLanguage(id)} /><span>{label}</span></label>)}</div>
      </Row>
    </Group>
    <AlertSettings alerts={state.alertDraft} error={state.alertError} hasPowerReading={hasPowerReading} />
    <Group id="updates-title" title={t("软件更新")}>
      <Row id="version-label" label={t("版本")} description={t(localUpdates ? "本机签名版请运行 bun run upgrade:local 更新。" : "启动后自动检查更新，默认确认后安装。系统软件包请通过包管理器更新。")}>
        <span className="setting-value">{version || "—"}</span>
        <button type="button" className="secondary-button" data-action="check-updates">{t("检查更新…")}</button>
      </Row>
      {isMacOS && <Row id="update-proxy-label" label={t("更新时使用系统代理")} description={t("使用 macOS 网络设置中的代理连接更新服务器。")}><Switch on={state.updateProxyDraft} labelledBy="update-proxy-label" action="toggle-update-proxy" /></Row>}
    </Group>
    </div>
  </div>;
}

export function AlertSettings({ alerts, error, hasPowerReading }: { alerts: SettingsState["alertDraft"]; error: string; hasPowerReading: boolean }) {
  const { t } = useTranslation();
  return <Group id="alerts-title" title={t("静默异常提醒")} note={t("关闭窗口后仍会监控。每次异常只发一条无声通知，恢复正常 {{seconds}} 秒后可再次提醒。", { seconds: rules.recoverySeconds })}>
    <Row id="alert-cpu-label" label={t("进程持续占用 CPU")} description={t("同一进程占用单核至少 {{percent}}%，持续 {{seconds}} 秒。", { percent: rules.cpuPercent, seconds: rules.cpuSeconds })}>
      <Switch on={alerts.cpu} labelledBy="alert-cpu-label" action="toggle-alert-cpu" />
    </Row>
    <Row id="alert-disk-label" label={t("磁盘可用空间不足")} description={t("当前用户可写空间低于 {{gb}} GB，持续 {{seconds}} 秒。", { gb: rules.diskGB, seconds: rules.diskSeconds })}>
      <Switch on={alerts.disk} labelledBy="alert-disk-label" action="toggle-alert-disk" />
    </Row>
    <Row id="alert-power-label" label={t("电池耗电过快")} description={hasPowerReading ? t("使用电池时，放电功率至少 {{watts}} W，持续 {{seconds}} 秒。", { watts: rules.powerWatts, seconds: rules.powerSeconds }) : t("当前无法读取电池放电功率，暂不提醒。")}>
      <Switch on={alerts.power} labelledBy="alert-power-label" action="toggle-alert-power" disabled={!hasPowerReading && !alerts.power} />
    </Row>
    {error && <div className="notice error" role="alert">{error === "denied" ? t("上次通知被拒绝。请在系统设置中允许 RockshinOps 发送通知。") : error === "unavailable" ? t("无法读取通知状态。") : t("上次提醒发送失败，请检查系统通知设置。")}</div>}
  </Group>;
}
