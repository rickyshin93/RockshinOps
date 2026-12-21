import { afterEach, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { alertRules, defaultAlerts, defaultBatteryIcon } from "../rockshinops.json";
import { i18n } from "../src/i18n";
import { AlertSettings, SettingsView } from "../src/settings-view";
import { preferencesDirty, restoreFailedPreferences, type SettingsState } from "../src/settings";

afterEach(() => { void i18n.changeLanguage("en"); });

test("failed settings writes roll back only the submitted changes, including individual switches", () => {
  const saved = {
    language: "zh", chargeManagement: false, energyThreshold: 1, batteryIcon: defaultBatteryIcon, menuBarItems: ["disk"], displayKeys: false, updateUseSystemProxy: false,
    sidebarTools: { calculator: true, clipboard: true }, alerts: { cpu: false, disk: false, power: false },
  };
  const pending = {
    ...saved, chargeManagement: true, energyThreshold: 2, batteryIcon: { ...defaultBatteryIcon, showPercent: false, style: "ios" }, menuBarItems: ["disk", "cpu"],
    sidebarTools: { ...saved.sidebarTools, calculator: false }, alerts: { ...saved.alerts, cpu: true },
  };
  const state = {
    preferences: saved, chargeManagementDraft: true, energyThresholdDraft: 2, batteryIconDraft: { ...pending.batteryIcon, lowPowerColor: false }, languageDraft: "en", menuBarDraft: [...pending.menuBarItems, "memory"],
    updateProxyDraft: false, displayKeysDraft: false,
    sidebarToolsDraft: { ...pending.sidebarTools, clipboard: false }, alertDraft: { ...pending.alerts, disk: true },
  } as SettingsState;
  restoreFailedPreferences(state, saved, pending);
  expect(state).toMatchObject({
    chargeManagementDraft: false, energyThresholdDraft: 1, languageDraft: "en", batteryIconDraft: { ...defaultBatteryIcon, lowPowerColor: false }, menuBarDraft: ["disk", "memory"],
    sidebarToolsDraft: { calculator: true, clipboard: false }, alertDraft: { cpu: false, disk: true, power: false },
  });
  expect(preferencesDirty(state)).toBe(true);
  restoreFailedPreferences(state, saved, {
    ...saved, batteryIcon: state.batteryIconDraft, language: "en", menuBarItems: [...state.menuBarDraft], sidebarTools: { ...state.sidebarToolsDraft }, alerts: { ...state.alertDraft },
  });
  expect(preferencesDirty(state)).toBe(false);
});

function render(hasPowerReading: boolean, power = false, alertError = "") {
  return renderToStaticMarkup(<AlertSettings alerts={{ ...defaultAlerts, power }} error={alertError} hasPowerReading={hasPowerReading} />);
}

test("silent alert switches use configured thresholds and explain notification denial", async () => {
  for (const language of ["zh", "en"]) {
    await i18n.changeLanguage(language);
    const html = render(true, false, "denied");
    expect(html).toContain(language === "zh" ? "静默异常提醒" : "Silent alerts");
    expect(html).toContain(language === "zh" ? "上次通知被拒绝" : "last notification was blocked");
    for (const value of [`${alertRules.cpuPercent}%`, `${alertRules.diskGB} GB`, `${alertRules.powerWatts} W`]) expect(html).toContain(value);
    for (const kind of ["cpu", "disk", "power"]) expect(html).toContain(`aria-checked="false" aria-labelledby="alert-${kind}-label" data-action="toggle-alert-${kind}"`);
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
    } as SettingsState;
    const view = (isMacOS: boolean, hasBattery = true) => renderToStaticMarkup(<SettingsView state={state} isMacOS={isMacOS}
      hasBattery={hasBattery} hasPowerReading={false} hasClipboardHistory={false} localUpdates={false} version="" onLanguage={() => {}} />);
    for (const language of ["zh", "en"]) {
      await i18n.changeLanguage(language);
      const html = view(true);
      expect(html).toContain("toggle-battery-percent");
      expect(html).toContain("toggle-low-power-color");
      expect(html).toContain('aria-checked="false" aria-labelledby="settings-charge-label" data-action="toggle-charge-management"');
      expect(view(false)).not.toContain("toggle-charge-management");
      expect(view(true, false)).not.toContain("toggle-charge-management");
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
    expect(view(true)).toContain('aria-checked="true" aria-labelledby="settings-charge-label" data-action="toggle-charge-management"');
    state.chargeManagementDraft = false;
    state.preferencesBusy = true;
    expect(view(true)).toMatch(/disabled="" role="switch" aria-checked="true" aria-labelledby="settings-charge-label"/);
    expect(view(true)).toContain("Saving…");
  } finally { globalThis.document = previous; }
});
