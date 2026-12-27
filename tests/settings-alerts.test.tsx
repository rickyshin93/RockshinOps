import { afterEach, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { alertRules, defaultAlerts, defaultBatteryIcon } from "../rockshinops.json";
import { i18n, t } from "../src/i18n";
import type { BatteryCareState } from "../src/battery-care";
import type { Preferences } from "../src/mygo";
import { createPreferencesStore, type PreferencesPort, type PreferencesState } from "../src/preferences-store";
import { AlertSettings, SettingsView } from "../src/settings-view";

afterEach(() => { void i18n.changeLanguage("en"); });

const noopPort = {} as PreferencesPort;

function renderAlerts(hasPowerReading: boolean, power = false, alertError = "") {
  return renderToStaticMarkup(<AlertSettings alerts={{ ...defaultAlerts, power }} error={alertError} hasPowerReading={hasPowerReading} showBatteryAlerts managed={false} />);
}

test("silent alert switches use configured thresholds and explain notification denial", async () => {
  for (const language of ["zh", "en"]) {
    await i18n.changeLanguage(language);
    const html = renderAlerts(true, false, "denied");
    expect(html).toContain(language === "zh" ? "静默提醒" : "Silent alerts");
    expect(html).toContain(t("充满时提醒"));
    expect(html).toContain(`${alertRules.batteryCelsius}°C`);
    expect(html).toContain(language === "zh" ? "上次通知被拒绝" : "last notification was blocked");
    for (const value of [`${alertRules.cpuPercent}%`, `${alertRules.diskGB} GB`, `${alertRules.powerWatts} W`]) expect(html).toContain(value);
    for (const kind of ["cpu", "disk", "power", "charged", "batteryHeat"]) expect(html).toContain(`aria-checked="false" aria-labelledby="alert-${kind}-label" data-action="toggle-alert-${kind}"`);
  }
});

test("unavailable battery wattage prevents opt-in but still allows switching off", () => {
  expect(renderAlerts(false)).toMatch(/<button[^>]*disabled=""[^>]*data-action="toggle-alert-power"/);
  expect(renderAlerts(false, true)).toMatch(/<button type="button" class="switch" role="switch" aria-checked="true"[^>]*data-action="toggle-alert-power"/);
});

test("macOS offers six battery icon choices with independent percentage and color switches", async () => {
  const previous = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const basePrefs: Preferences = {
      chargeManagement: false,
      energyThreshold: 1,
      language: "en",
      menuBarItems: ["battery"],
      batteryIcon: { ...defaultBatteryIcon },
      alerts: { ...defaultAlerts },
      displayKeys: false,
      updateUseSystemProxy: false,
      sidebarTools: { calculator: true, clipboard: false },
    };
    const view = (overrides: Partial<PreferencesState>, care: BatteryCareState = {}, isMacOS = true, hasBattery = true) => {
      const store = createPreferencesStore(noopPort, { preferences: basePrefs, draft: basePrefs, ...overrides });
      return renderToStaticMarkup(<SettingsView store={store} care={care} isMacOS={isMacOS} hasBattery={hasBattery} hasPowerReading={false} hasClipboardHistory={false} localUpdates={false} version="" />);
    };
    for (const language of ["zh", "en"]) {
      await i18n.changeLanguage(language);
      const html = view({});
      expect(html).toContain("toggle-battery-percent");
      expect(html).toContain("toggle-low-power-color");
      expect(html).not.toContain("toggle-charge-management");
      expect(html).toContain('data-action="open-charge-settings"');
      expect(html).toContain(t("未开启"));
      for (const other of [view({}, {}, false, true), view({}, {}, true, false)]) {
        expect(other).not.toMatch(/open-charge-settings|toggle-alert-charged|toggle-alert-batteryHeat/);
        expect(other).toContain("toggle-alert-power");
      }
      expect(html.match(/role="option"/g)).toHaveLength(6);
      for (const value of ["none", "rockshin", "status", "macos", "color", "ios"]) {
        expect(html).toContain(`aria-selected="${value === "macos"}" value="${value}"`);
      }
      expect(html).toContain(language === "zh" ? "macOS 原生" : "macOS native");
      expect(view({}, {}, false)).not.toContain("battery-style-trigger");
    }
    expect(view({ draft: { ...basePrefs, menuBarItems: [] } })).not.toContain("battery-style-trigger");
    const managedPrefs = { ...basePrefs, chargeManagement: true };
    expect(view({ preferences: managedPrefs, draft: managedPrefs }, { care: { managementEnabled: true, limit: 89 } as BatteryCareState["care"] })).toContain("On · 89% limit");
    expect(view({ preferences: managedPrefs, draft: managedPrefs }, { care: { managementEnabled: true, limit: 89 } as BatteryCareState["care"] })).toContain(t("达到上限或充满时提醒"));
    expect(view({ preferences: managedPrefs, draft: managedPrefs }, { care: { managementEnabled: true, limit: 89, pending: true } as BatteryCareState["care"] })).toContain("89% limit pending");
    expect(view({ preferences: managedPrefs, draft: managedPrefs }, { care: { managementEnabled: true, limit: 89, temporary: true } as BatteryCareState["care"] })).toContain("Limit paused by macOS");
    expect(view({ preferences: managedPrefs, draft: managedPrefs }, { care: { managementEnabled: true, limit: 89, topUpFrom: 89 } as BatteryCareState["care"] })).toContain("Charging to full");
    expect(view({ preferences: managedPrefs, draft: managedPrefs }, { careReadError: "read failed" })).toContain("Limit unavailable");
    expect(view({ preferences: managedPrefs, draft: { ...managedPrefs, chargeManagement: false }, preferencesBusy: true })).toContain("Saving…");
  } finally { globalThis.document = previous; }
});
