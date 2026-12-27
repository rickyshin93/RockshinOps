import { useState, useSyncExternalStore, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import type { LauncherAppearance } from "./mygo";
import { preferencesStore, type PreferencesStore } from "./preferences-store";
import { Group, Row, Switch } from "./settings-controls";
import { acceleratorFromEvent, formatShortcut } from "./shortcut";
import {
  launcherFontSizes,
  launcherRadii,
  launcherSeparations,
  launcherThemes,
  launcherWidths,
  normalizeLauncherAppearance,
} from "./launcher-appearance";
import clipboardModeIconURL from "./assets/launcher-clipboard-icon.png";

// Click, then press the new shortcut; Escape or leaving the control cancels.
function ShortcutRecorder({ value, isMacOS, disabled, labelledBy, onChange }: { value: string; isMacOS: boolean; disabled: boolean; labelledBy: string; onChange: (shortcut: string) => void }) {
  const { t } = useTranslation();
  const [recording, setRecording] = useState(false);
  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (!recording) return;
    event.preventDefault();
    event.stopPropagation();
    if (event.key === "Escape" && !event.metaKey && !event.ctrlKey && !event.altKey) { setRecording(false); return; }
    const shortcut = acceleratorFromEvent(event.nativeEvent);
    if (!shortcut) return;
    setRecording(false);
    if (shortcut !== value) onChange(shortcut);
  };
  // WebKit does not focus buttons on click; recording needs keyboard focus.
  return <button type="button" className={recording ? "shortcut-recorder recording" : "shortcut-recorder"} aria-labelledby={labelledBy} disabled={disabled} onClick={event => { event.currentTarget.focus(); setRecording(true); }} onKeyDown={onKeyDown} onBlur={() => setRecording(false)}>{recording ? t("按下快捷键…") : formatShortcut(value, isMacOS)}</button>;
}

function LauncherPreview({ appearance }: { appearance: LauncherAppearance }) {
  const { t } = useTranslation();
  return <div className="launcher-preview-stage" aria-label={t("浅色窗口背景上的实时预览")}>
    <div className="launcher-preview-backdrop" aria-hidden="true">
      <div className="launcher-preview-line long" />
      <div className="launcher-preview-line mid" />
      <div className="launcher-preview-line long" />
      <div className="launcher-preview-line short" />
    </div>
    <div
      className="launcher-preview-card"
      data-theme={appearance.theme}
      data-width={appearance.width}
      data-font-size={appearance.fontSize}
      data-radius={appearance.radius}
      data-separation={appearance.separation}
    >
      <div className="launcher-preview-search">
        <div className="launcher-preview-well">
          <svg className="launcher-preview-glass" viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="8" /><path d="m21 21-4.3-4.3" /></svg>
          <span className="launcher-preview-query">{t("搜索应用、文件、动作或换算")}</span>
        </div>
        <span className="launcher-preview-mode" aria-hidden="true">
          <img src={clipboardModeIconURL} alt="" draggable={false} />
        </span>
      </div>
      <div className="launcher-preview-list">
        <div className="launcher-preview-row selected">
          <span className="launcher-preview-icon" aria-hidden="true" />
          <div className="launcher-preview-copy"><strong>Safari</strong><small>/Applications/Safari.app</small></div>
          <span className="launcher-preview-action">{t("打开")}<kbd>↵</kbd></span>
        </div>
        <div className="launcher-preview-row">
          <span className="launcher-preview-icon muted" aria-hidden="true" />
          <div className="launcher-preview-copy"><strong>1024 MiB</strong><small>1 GiB → MiB</small></div>
        </div>
      </div>
    </div>
  </div>;
}

function SegmentedChoice({ name, labelledBy, value, disabled, options, onChange }: { name: string; labelledBy: string; value: string; disabled: boolean; options: readonly (readonly [string, string, ...unknown[]])[]; onChange: (value: string) => void }) {
  const { t } = useTranslation();
  return <div className="segmented" role="radiogroup" aria-labelledby={labelledBy}>
    {options.map(([id, label]) => <label key={id}>
      <input type="radio" name={name} value={id} checked={value === id} disabled={disabled} onChange={() => onChange(id)} />
      <span>{t(label)}</span>
    </label>)}
  </div>;
}

export function LauncherSettingsView({ store = preferencesStore, isMacOS }: { store?: PreferencesStore; isMacOS: boolean }) {
  const { t } = useTranslation();
  const state = useSyncExternalStore(store.subscribe, store.get, store.get);
  const launcher = state.launcher;
  if (!launcher) return <div className="empty-state"><h2>{t("读取设置")}</h2><p>{state.launcherError || t("正在读取本机偏好…")}</p>{state.launcherError && <button type="button" className="secondary-button" data-action="load-launcher" onClick={() => { void store.loadLauncher(); }}>{t("重试")}</button>}</div>;
  const appearance = normalizeLauncherAppearance(launcher.appearance);
  const updateAppearance = (patch: Partial<LauncherAppearance>) => { void store.setLauncherAppearance({ ...appearance, ...patch }); };

  return <div className="settings-column launcher-settings-page">
    {(state.launcherError || launcher.error) && <div className="notice error" role="alert">{state.launcherError || launcher.error}</div>}
    <Group id="launcher-title" title={t("启用与快捷键")}>
      <Row id="launcher-label" label={t("启用启动器")} description={t("按快捷键在任意应用上方搜索并打开应用和文件。")}><Switch on={launcher.enabled} labelledBy="launcher-label" action="toggle-launcher" disabled={state.launcherBusy} onClick={() => { void store.setLauncher(!launcher.enabled, launcher.files, launcher.shortcut); }} /></Row>
      <Row id="launcher-shortcut-label" label={t("唤出快捷键")} description={t("点击后按下新的快捷键，按 Esc 取消。")}><ShortcutRecorder value={launcher.shortcut} isMacOS={isMacOS} disabled={state.launcherBusy} labelledBy="launcher-shortcut-label" onChange={shortcut => { void store.setLauncher(launcher.enabled, launcher.files, shortcut); }} /></Row>
      {launcher.enabled && launcher.spotlightConflict && <div className="notice warning" role="status">{t("聚焦搜索仍占用 ⌘ Space，按下时两者会同时弹出。请在“键盘快捷键 › 聚焦”中关闭“显示聚焦搜索”。")}<button type="button" className="secondary-button" data-action="open-shortcut-settings" onClick={() => { void store.openShortcutSettings(); }}>{t("打开键盘设置")}</button></div>}
    </Group>
    <Group id="launcher-appearance-title" title={t("外观与主题")}>
      <LauncherPreview appearance={appearance} />
      <div className="settings-row launcher-theme-row">
        <div className="setting-copy">
          <span id="launcher-theme-label" className="setting-label">{t("主题")}</span>
          <p>{t("选择面板配色，深色或浅灰底色在浅色窗口上方更容易分离。")}</p>
        </div>
        <div className="launcher-theme-grid" role="radiogroup" aria-labelledby="launcher-theme-label">
          {launcherThemes.map(preset => <button
            key={preset.id}
            type="button"
            role="radio"
            aria-checked={appearance.theme === preset.id}
            data-launcher-theme={preset.id}
            className={appearance.theme === preset.id ? "launcher-theme-card selected" : "launcher-theme-card"}
            disabled={state.launcherBusy}
            onClick={() => updateAppearance({ theme: preset.id })}
          >
            <span className="launcher-theme-swatch" style={{ background: preset.surface, boxShadow: `inset 0 0 0 1px ${preset.border}` }}>
              <span className="launcher-theme-swatch-well" style={{ background: preset.well }} />
              <span className="launcher-theme-swatch-sel" style={{ background: preset.selection }}>
                <span className="launcher-theme-swatch-accent" style={{ background: preset.accent }} />
              </span>
            </span>
            <span className="launcher-theme-name">{t(preset.label)}</span>
          </button>)}
        </div>
      </div>
      <Row id="launcher-width-label" label={t("面板宽度")} description={t("调整搜索框与结果列表的展示宽度。")}>
        <SegmentedChoice name="launcher-width" labelledBy="launcher-width-label" value={appearance.width} disabled={state.launcherBusy} options={launcherWidths} onChange={width => updateAppearance({ width })} />
      </Row>
      <Row id="launcher-font-label" label={t("文字大小")} description={t("同时调整输入框与结果行的字号和行高。")}>
        <SegmentedChoice name="launcher-font" labelledBy="launcher-font-label" value={appearance.fontSize} disabled={state.launcherBusy} options={launcherFontSizes} onChange={fontSize => updateAppearance({ fontSize })} />
      </Row>
      <Row id="launcher-radius-label" label={t("圆角风格")} description={t("控制外框与选中高亮条的同心圆角。")}>
        <SegmentedChoice name="launcher-radius" labelledBy="launcher-radius-label" value={appearance.radius} disabled={state.launcherBusy} options={launcherRadii} onChange={radius => updateAppearance({ radius })} />
      </Row>
      <Row id="launcher-separation-label" label={t("背景分离度")} description={t("增强外轮廓边线与悬浮阴影，在纯白窗口上方更易分辨边界。")}>
        <SegmentedChoice name="launcher-separation" labelledBy="launcher-separation-label" value={appearance.separation} disabled={state.launcherBusy} options={launcherSeparations} onChange={separation => updateAppearance({ separation })} />
      </Row>
    </Group>
    {launcher.enabled && <Group id="launcher-search-title" title={t("搜索范围")}>
      <Row id="launcher-files-label" label={t("搜索文件")} description={isMacOS ? t("只索引个人文件夹中的文件名，不读取内容；包含 iCloud 云盘，跳过依赖、缓存和其他 App 的私有目录。") : t("只索引个人文件夹中的文件名，不读取内容；跳过依赖和缓存。")}><span className="setting-value">{launcher.files ? launcher.indexing ? t("正在建立索引…") : t("{{count}} 个项目", { count: launcher.fileCount.toLocaleString() }) : ""}</span><Switch on={launcher.files} labelledBy="launcher-files-label" action="toggle-launcher-files" disabled={state.launcherBusy} onClick={() => { void store.setLauncher(launcher.enabled, !launcher.files, launcher.shortcut); }} /></Row>
      {isMacOS && <Row id="launcher-wechat-label" label={t("搜索微信文件（仅本次运行）")} description={t("手动开启后索引微信收到的文件，macOS 可能请求访问其他 App 的数据。退出应用后自动关闭，下次启动不会扫描微信目录。")}><Switch on={launcher.weChat} labelledBy="launcher-wechat-label" action="toggle-launcher-wechat" disabled={state.launcherBusy || !launcher.files} onClick={() => { void store.toggleLauncherWeChat(); }} /></Row>}
    </Group>}
    {launcher.enabled && <Group id="launcher-commands" title={t("快捷动作与换算")} note={t("常用应用和文件会优先显示。使用记录仅保存在本机。")}>
      <Row id="launcher-convert" label={t("回车复制换算结果")} description="now · 1700000000 · 1 GiB to MiB · 255 to hex · base64 hello · url decode a%20b">{null}</Row>
      <Row id="launcher-process" label={t("查端口或进程")} description={t("试试 :3000 或 kill 1234。强制退出前需确认进程名和 PID。")}>{null}</Row>
      {isMacOS && <Row id="launcher-mac" label={t("本机动作")} description={t("输入蓝牙设备名、awake、theme 或 lock。按 ⌘4 查看剪贴板。")}>{null}</Row>}
    </Group>}
  </div>;
}
