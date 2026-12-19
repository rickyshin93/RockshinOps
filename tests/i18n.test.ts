import { defaultBatteryIcon } from "../rockshinops.json";
import { afterEach, describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { i18n, resolveLanguage, t } from "../src/i18n";
import { preferencesDirty, type SettingsState } from "../src/settings";
import en from "../internal/localization/en.json";
import zh from "../internal/localization/zh.json";

afterEach(() => { void i18n.changeLanguage("en"); });

describe("language selection", () => {
  test.each([
    [["zh-Hans-CN", "en-US"], "zh"], [["zh-TW"], "zh"], [["en-GB", "zh"], "en"],
    [["fr-FR", "zh-HK"], "zh"], [["fr-FR"], "en"], [[], "en"],
  ] as const)("resolves preferred languages %j", (languages, expected) => {
    expect(resolveLanguage(languages)).toBe(expected);
  });
  test("changing an individual preference makes settings saveable", () => {
    const sidebarTools = { calculator: true, clipboard: true };
    const alerts = { cpu: false, disk: false, power: false };
    const preferences = { alerts, energyThreshold: 1, language: "system", batteryIcon: defaultBatteryIcon, menuBarItems: ["disk"], displayKeys: false, updateUseSystemProxy: false, sidebarTools };
    const state: SettingsState = { startup: { enabled: true, available: true, error: "" }, startupBusy: false, startupError: "", launcher: null, launcherBusy: false, launcherError: "", preferences, energyThresholdDraft: 1, alertDraft: { ...alerts }, alertError: "", languageDraft: "system", batteryIconDraft: defaultBatteryIcon, menuBarDraft: ["disk"], displayKeysDraft: false, trayPreview: null, updateProxyDraft: false, sidebarToolsDraft: { ...sidebarTools }, preferencesBusy: false, preferencesError: "" };
    expect(preferencesDirty(state)).toBe(false);
    state.energyThresholdDraft = 0;
    expect(preferencesDirty(state)).toBe(true);
    state.energyThresholdDraft = preferences.energyThreshold;
    for (const kind of ["cpu", "disk", "power"] as const) {
      state.alertDraft[kind] = true;
      expect(preferencesDirty(state)).toBe(true);
      state.alertDraft[kind] = false;
      expect(preferencesDirty(state)).toBe(false);
    }
    state.displayKeysDraft = true;
    expect(preferencesDirty(state)).toBe(true);
    state.displayKeysDraft = false;
    state.languageDraft = "en";
    expect(preferencesDirty(state)).toBe(true);
    state.preferences = { ...preferences, language: "en" };
    expect(preferencesDirty(state)).toBe(false);
    state.updateProxyDraft = true;
    expect(preferencesDirty(state)).toBe(true);
    state.updateProxyDraft = false;
    state.sidebarToolsDraft.calculator = false;
    expect(preferencesDirty(state)).toBe(true);
    state.sidebarToolsDraft.calculator = true;
    state.sidebarToolsDraft.clipboard = false;
    expect(preferencesDirty(state)).toBe(true);
  });
  test("switches existing translations without reinitializing the app", async () => {
    await i18n.changeLanguage("zh");
    expect(t("设置")).toBe("设置");
    expect(t("normal")).toBe("正常");
    await i18n.changeLanguage("en");
    expect(t("设置")).toBe("Settings");
    expect(t("normal")).toBe("Normal");
  });
});

test("both catalogs cover UI keys and preserve interpolation contracts", () => {
  expect(Object.keys(en).sort()).toEqual(Object.keys(zh).sort());
  for (const [key, value] of Object.entries(en)) {
    expect(value.trim().length, key).toBeGreaterThan(0);
    expect(value, key).not.toMatch(/[\u4e00-\u9fff]/);
    const placeholders = (text: string) => [...text.matchAll(/{{\w+}}|%[-.\d]*[a-z%]/g)].map(match => match[0]).sort();
    expect(placeholders(value), key).toEqual(placeholders(zh[key as keyof typeof zh]));
  }
  for (const path of ["src/main.ts", "src/views.ts", "src/battery-care.ts", "src/battery-popup.ts", "src/charge-controller.ts", "src/ports-view.ts", "src/sensors-view.ts", "src/devices-view.ts", "src/charts.ts", "src/format.ts", "src/dropdown.ts", "src/settings-view.tsx", "src/launcher-settings-view.tsx", "src/launcher.ts", "src/calculator-view.tsx", "src/calculator-settings.tsx", "src/menu-bar-view.tsx", "src/space-view.tsx", "src/cleanup-view.tsx", "src/cleanup-confirmation.tsx", "src/app-uninstall.ts"]) {
    const source = readFileSync(path, "utf8");
    for (const match of source.matchAll(/\bt\(["']([^"']+)["']/g)) expect(Object.hasOwn(en, match[1]!), `${path}: ${match[1]}`).toBe(true);
  }
});
