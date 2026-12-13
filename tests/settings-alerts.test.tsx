import { afterEach, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { alertRules, defaultAlerts } from "../rockshinops.json";
import { i18n } from "../src/i18n";
import { AlertSettings } from "../src/settings-view";
import { preferencesDirty, restoreFailedPreferences, type SettingsState } from "../src/settings";

afterEach(() => { void i18n.changeLanguage("en"); });

test("failed settings writes roll back only the submitted changes, including individual switches", () => {
  const saved = {
    language: "zh", menuBarItems: ["disk"], displayKeys: false, hideDockOnClose: false, updateUseSystemProxy: false,
    sidebarTools: { calculator: true, clipboard: true }, alerts: { cpu: false, disk: false, power: false },
  };
  const pending = {
    ...saved, menuBarItems: ["disk", "cpu"], hideDockOnClose: true,
    sidebarTools: { ...saved.sidebarTools, calculator: false }, alerts: { ...saved.alerts, cpu: true },
  };
  const state = {
    preferences: saved, languageDraft: "en", menuBarDraft: [...pending.menuBarItems, "memory"], hideDockDraft: true,
    updateProxyDraft: false, displayKeysDraft: false,
    sidebarToolsDraft: { ...pending.sidebarTools, clipboard: false }, alertDraft: { ...pending.alerts, disk: true },
  } as SettingsState;
  restoreFailedPreferences(state, saved, pending);
  expect(state).toMatchObject({
    hideDockDraft: false, languageDraft: "en", menuBarDraft: ["disk", "memory"],
    sidebarToolsDraft: { calculator: true, clipboard: false }, alertDraft: { cpu: false, disk: true, power: false },
  });
  expect(preferencesDirty(state)).toBe(true);
  restoreFailedPreferences(state, saved, {
    ...saved, language: "en", menuBarItems: [...state.menuBarDraft], sidebarTools: { ...state.sidebarToolsDraft }, alerts: { ...state.alertDraft },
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
