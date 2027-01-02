import { useEffect, useState, useSyncExternalStore } from "react";
import { useTranslation } from "react-i18next";
import { Group, Row, Switch } from "./settings-controls";
import { ShortcutRecorder } from "./shortcut-recorder";
import { screenshotStore } from "./screenshot-store";

export function ScreenshotGroup({ store = screenshotStore }) {
  const { t, i18n } = useTranslation();
  const { value, busy, error } = useSyncExternalStore(store.subscribe, store.get, store.get);
  const [directory, setDirectory] = useState<string>();
  useEffect(() => {
    const refresh = () => { void store.refresh(); };
    refresh();
    window.addEventListener("focus", refresh);
    return () => window.removeEventListener("focus", refresh);
  }, [store, i18n.resolvedLanguage]);

  if (value && !value.supported) return null;
  const settings = value?.settings;
  const message = error || value?.error;
  return <Group id="screenshot-title" title={t("截图与贴图")} note={t("文字识别在本机完成。主动复制的图片或文字可能保存在剪贴板历史中。")}>
    {settings && <>
      <Row id="screenshot-enable" label={t("启用截图")} description={t("支持截图、滚动截图、录屏、标注、贴图和文字识别。")}>
        <Switch on={settings.enabled} labelledBy="screenshot-enable" action="toggle-screenshot" disabled={busy}
          onClick={() => { void store.save({ enabled: !settings.enabled }); }} />
      </Row>
      <Row id="screenshot-shortcut" label={t("截图快捷键")} description={t("点击后按下新的快捷键，按 Esc 取消。")}>
        <ShortcutRecorder value={settings.shortcut} disabled={busy} isMacOS labelledBy="screenshot-shortcut"
          onChange={shortcut => { void store.save({ shortcut }); }} />
      </Row>
      <Row id="recording-shortcut" label={t("录屏快捷键")} description={t("框选后选择 MP4 或 GIF，点击开始录制。")}>
        <ShortcutRecorder value={settings.recordingShortcut} disabled={busy} isMacOS labelledBy="recording-shortcut"
          onChange={recordingShortcut => { void store.save({ recordingShortcut }); }} />
      </Row>
      {settings.enabled && <Row id="screenshot-permission" label={t("屏幕录制权限")}
        description={value.permission ? t("已允许") : t("首次授权后，请退出并重新打开 RockshinOps。")}>
        {!value.permission && <button type="button" data-action="request-screenshot-permission" className="secondary-button"
          disabled={busy} onClick={() => { void store.request(); }}>{t("允许屏幕录制…")}</button>}
      </Row>}
      <Row id="screenshot-format" label={t("保存格式")}>
        <div className="segmented" role="radiogroup" aria-labelledby="screenshot-format">
          {(["png", "jpg"] as const).map(format => <label key={format}>
            <input type="radio" name="screenshot-format" value={format} checked={settings.format === format}
              disabled={busy} onChange={() => { void store.save({ format }); }} />
            <span>{format === "png" ? "PNG" : "JPEG"}</span>
          </label>)}
        </div>
      </Row>
      <form className="settings-row screenshot-directory" onSubmit={event => {
        event.preventDefault();
        if (directory && directory !== settings.saveDir) {
          void store.save({ saveDir: directory })?.then(() => { if (!store.get().error) setDirectory(undefined); });
        }
      }}>
        <label className="setting-label" htmlFor="screenshot-dir">{t("保存到")}</label>
        <input id="screenshot-dir" value={directory ?? settings.saveDir} disabled={busy} required spellCheck={false}
          onChange={event => setDirectory(event.target.value)}
          onKeyDown={event => { if (event.key === "Escape") setDirectory(undefined); }} />
        <button className="secondary-button" type="submit" disabled={busy || !directory || directory === settings.saveDir}>{t("保存")}</button>
      </form>
    </>}
    {message && <div className="notice error" role="alert">{message}
      {(!settings || (settings.enabled && (!value.registered || value.error))) && <button type="button" className="secondary-button" disabled={busy}
        onClick={() => { void (settings ? store.save({}) : store.refresh()); }}>{t("重试")}</button>}
    </div>}
    {!settings && !error && <p className="settings-note" role="status">{t("正在读取本机偏好…")}</p>}
  </Group>;
}
