import { afterEach, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { alertRules, defaultAlerts } from "../rockshinops.json";
import { i18n } from "../src/i18n";
import { AlertSettings } from "../src/settings-view";

afterEach(() => { void i18n.changeLanguage("en"); });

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
