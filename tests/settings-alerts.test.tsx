import { afterEach, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { alertRules, defaultAlerts, defaultBatteryIcon } from "../rockshinops.json";
import { i18n, t } from "../src/i18n";
import type { BatteryCareState } from "../src/battery-care";
import { AlertSettings, SettingsView } from "../src/settings-view";
import { preferencesDirty, restoreFailedPreferences, type SettingsState } from "../src/settings";

afterEach(() => { void i18n.changeLanguage("en"); });

test("failed settings writes roll back only the submitted changes, including individual switches", () => {
  const saved = {
    language: "zh", chargeManagement: false, energyThreshold: 1, batteryIcon: defaultBatteryIcon, menuBarItems: ["disk"], displayKeys: false, updateUseSystemProxy: false,
    sidebarTools: { calculator: true, clipboard: true }, alerts: defaultAlerts,
  };
  const pending = {
    ...saved, chargeManagement: true, energyThreshold: 2, batteryIcon: { ...defaultBatteryIcon, showPercent: false, style: "ios" }, menuBarItems: ["disk", "cpu"],
    sidebarTools: { ...saved.sidebarTools, calculator: false }, alerts: { ...saved.alerts, cpu: true, charged: true, batteryHeat: true },
  };
  const state = {
    preferences: saved, chargeManagementDraft: true, energyThresholdDraft: 2, batteryIconDraft: { ...pending.batteryIcon, lowPowerColor: false }, languageDraft: "en", menuBarDraft: [...pending.menuBarItems, "memory"],
    updateProxyDraft: false, displayKeysDraft: false,
    sidebarToolsDraft: { ...pending.sidebarTools, clipboard: false }, alertDraft: { ...pending.alerts, disk: true },
  } as SettingsState;
  restoreFailedPreferences(state, saved, pending);
  expect(state).toMatchObject({
    chargeManagementDraft: false, energyThresholdDraft: 1, languageDraft: "en", batteryIconDraft: { ...defaultBatteryIcon, lowPowerColor: false }, menuBarDraft: ["disk", "memory"],
    sidebarToolsDraft: { calculator: true, clipboard: false }, alertDraft: { ...defaultAlerts, disk: true },
  });
  expect(preferencesDirty(state)).toBe(true);
  restoreFailedPreferences(state, saved, {
    ...saved, batteryIcon: state.batteryIconDraft, language: "en", menuBarItems: [...state.menuBarDraft], sidebarTools: { ...state.sidebarToolsDraft }, alerts: { ...state.alertDraft },
  });
  expect(preferencesDirty(state)).toBe(false);
});

function render(hasPowerReading: boolean, power = false, alertError = "") {
  return renderToStaticMarkup(<AlertSettings alerts={{ ...defaultAlerts, power }} error={alertError} hasPowerReading={hasPowerReading} showBatteryAlerts managed={false} />);
}

test("silent alert switches use configured thresholds and explain notification denial", async () => {
  for (const language of ["zh", "en"]) {
    await i18n.changeLanguage(language);
    const html = render(true, false, "denied");
    expect(html).toContain(language === "zh" ? "静默提醒" : "Silent alerts");
    expect(html).toContain(t("充满时提醒"));
    expect(html).toContain(`${alertRules.batteryCelsius}°C`);
    expect(html).toContain(language === "zh" ? "上次通知被拒绝" : "last notification was blocked");
    for (const value of [`${alertRules.cpuPercent}%`, `${alertRules.diskGB} GB`, `${alertRules.powerWatts} W`]) expect(html).toContain(value);
    for (const kind of ["cpu", "disk", "power", "charged", "batteryHeat"]) expect(html).toContain(`aria-checked="false" aria-labelledby="alert-${kind}-label" data-action="toggle-alert-${kind}"`);
  }
});

test("unavailable battery wattage prevents opt-in but still allows switching off", () => {
  expect(render(false)).toMatch(/<button[^>]*disabled=""[^>]*data-action="toggle-alert-power"/);
  expect(render(false, true)).toMatch(/<button type="button" class="switch" role="switch" aria-checked="true"[^>]*data-action="toggle-alert-power"/);
});

test("macOS offers six battery icon choices with independent percentage and color switches", async () => {
  const previous = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const state = {
      preferences: { chargeManagement: false }, chargeManagementDraft: false, menuBarDraft: ["battery"], batteryIconDraft: defaultBatteryIcon,
      alertDraft: defaultAlerts, sidebarToolsDraft: { calculator: true, clipboard: false },
    } as SettingsState & BatteryCareState;
    const view = (isMacOS: boolean, hasBattery = true) => renderToStaticMarkup(<SettingsView state={state} isMacOS={isMacOS}
      hasBattery={hasBattery} hasPowerReading={false} hasClipboardHistory={false} localUpdates={false} version="" onLanguage={() => {}} />);
    for (const language of ["zh", "en"]) {
      await i18n.changeLanguage(language);
      const html = view(true);
      expect(html).toContain("toggle-battery-percent");
      expect(html).toContain("toggle-low-power-color");
      expect(html).not.toContain("toggle-charge-management");
      expect(html).toContain('data-action="open-charge-settings"');
      expect(html).toContain(t("未开启"));
      for (const other of [view(false), view(true, false)]) {
        expect(other).not.toMatch(/open-charge-settings|toggle-alert-charged|toggle-alert-batteryHeat/);
        expect(other).toContain("toggle-alert-power");
      }
      expect(html.match(/role="option"/g)).toHaveLength(6);
      for (const value of ["none", "rockshin", "status", "macos", "color", "ios"]) {
        expect(html).toContain(`aria-selected="${value === "macos"}" value="${value}"`);
      }
      expect(html).toContain(language === "zh" ? "macOS 原生" : "macOS native");
      expect(view(false)).not.toContain("battery-style-trigger");
    }
    state.menuBarDraft = [];
    expect(view(true)).not.toContain("battery-style-trigger");
    state.preferences!.chargeManagement = true;
    state.chargeManagementDraft = true;
    state.care = { managementEnabled: true, limit: 89 } as BatteryCareState["care"];
    expect(view(true)).toContain("On · 89% limit");
    expect(view(true)).toContain(t("达到上限或充满时提醒"));
    state.care!.pending = true;
    expect(view(true)).toContain("89% limit pending");
    state.care!.pending = false;
    state.care!.temporary = true;
    expect(view(true)).toContain("Limit paused by macOS");
    state.care!.topUpFrom = 89;
    expect(view(true)).toContain("Charging to full");
    state.care = undefined;
    state.careReadError = "read failed";
    expect(view(true)).toContain("Limit unavailable");
    state.chargeManagementDraft = false;
    state.preferencesBusy = true;
    expect(view(true)).toContain("Saving…");
  } finally { globalThis.document = previous; }
});
