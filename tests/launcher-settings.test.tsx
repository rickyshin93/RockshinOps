import { defaultBatteryIcon } from "../rockshinops.json";
import { afterEach, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { LauncherSettingsView } from "../src/launcher-settings-view";
import { defaultLauncherAppearance } from "../src/launcher-appearance";
import { i18n } from "../src/i18n";
import type { LauncherAppearance } from "../src/mygo";
import type { SettingsState } from "../src/settings";

afterEach(async () => { await i18n.changeLanguage("en"); });

function render(files: boolean, weChat = false, isMacOS = true, busy = false, appearance: LauncherAppearance = defaultLauncherAppearance) {
  const state: SettingsState = {
    launcher: { enabled: true, files, weChat, shortcut: "Alt+Space", appearance, spotlightConflict: false, indexing: false, fileCount: 2, error: "" },
    launcherBusy: busy, launcherError: "", startup: null, startupBusy: false, startupError: "",
    preferences: null, batteryIconDraft: defaultBatteryIcon, menuBarDraft: [], trayPreview: null, languageDraft: "en", updateProxyDraft: false,
    alertDraft: { cpu: false, disk: false, power: false }, alertError: "", displayKeysDraft: false,
    sidebarToolsDraft: { calculator: true, clipboard: true }, preferencesBusy: false, preferencesError: "",
  };
  return renderToStaticMarkup(<LauncherSettingsView state={state} isMacOS={isMacOS} onLauncherShortcut={() => {}} onLauncherAppearance={() => {}} />);
}

test("WeChat search explains the session limit and requires ordinary file search", async () => {
  await i18n.changeLanguage("en");
  const off = render(false);
  expect(off).toContain("this session only");
  expect(off).toContain("next launch will not scan WeChat directories");
  expect(off).toMatch(/<button[^>]*disabled=""[^>]*aria-checked="false"[^>]*data-action="toggle-launcher-wechat"/);
  expect(render(true, true)).toMatch(/<button[^>]*aria-checked="true"[^>]*data-action="toggle-launcher-wechat"/);
  expect(render(true, false, true, true)).toMatch(/<button[^>]*disabled=""[^>]*data-action="toggle-launcher-wechat"/);
  expect(render(true, false, false)).not.toContain("toggle-launcher-wechat");
  expect(render(true, false, false)).not.toContain("iCloud");
});

test("Launcher appearance settings render theme presets, adjustable parameters and live preview", async () => {
  await i18n.changeLanguage("zh");
  const html = render(true, false, true, false, { theme: "obsidian", width: "wide", fontSize: "large", radius: "round", separation: "strong" });
  expect(html).toContain("外观与主题");
  expect(html).toContain('data-theme="obsidian"');
  expect(html).toContain('data-width="wide"');
  expect(html).toContain('data-font-size="large"');
  expect(html).toContain('data-radius="round"');
  expect(html).toContain('data-separation="strong"');
  expect(html).toMatch(/aria-checked="true"[^>]*data-launcher-theme="obsidian"/);
  for (const theme of ["frost", "slate", "paper", "obsidian", "midnight"]) {
    expect(html).toContain(`data-launcher-theme="${theme}"`);
  }
  const order = [...html.matchAll(/data-launcher-theme="([^"]+)"/g)].map(m => m[1]);
  expect(order).toEqual(["frost", "slate", "paper", "obsidian", "midnight"]);
  expect(defaultLauncherAppearance.theme).toBe("frost");
});
