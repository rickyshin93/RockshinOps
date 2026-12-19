import { afterEach, beforeEach, expect, test } from "bun:test";
import { chargeControls, chargeManagement, type ChargePanelState, chargeTarget, powerFlow } from "../src/battery-care";
import { receiveChargePolicy } from "../src/charge-controller";
import type { Battery, BatteryCare } from "../src/mygo";
import type { ViewState } from "../src/views";
import { t } from "../src/i18n";

const original = globalThis.document;
beforeEach(() => {
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
});
afterEach(() => { globalThis.document = original; });

function controls(partial: Partial<BatteryCare>, connected = true, chargeDraft?: string) {
  const state = {
    snapshot: { battery: { externalPower: connected, percent: 65 }, topCPU: [] },
    chargeDraft, care: { limit: 80, levels: [80, 90, 100], ...partial },
  } as ChargePanelState;
  return chargeControls(state);
}

function settings(partial: Partial<BatteryCare>) {
  return chargeManagement({ snapshot: { battery: { externalPower: true, percent: 65, watts: -18.01 }, topCPU: [] }, care: { limit: 80, levels: [80, 90, 100], ...partial } } as ViewState);
}

test("charge buttons use only native choices and lock on conflicts and foreign overrides", () => {
  const normal = settings({});
  expect(normal).toContain('data-limit="80" class="selected" aria-pressed="true"');
  expect(normal).not.toContain('data-limit="85"');
  expect(controls({})).not.toContain('data-charge="topUp" disabled');
  expect(controls({})).not.toContain("toggle-alert");
  expect(controls({}, false)).toContain('data-charge="topUp" disabled');
  for (const state of [{ conflict: true }, { temporary: true }]) {
    const html = controls(state);
    expect(settings(state).match(/data-limit="\d+"[^>]*disabled/g)).toHaveLength(3);
    expect(html.match(/data-charge-input="\w+"[^>]*disabled/g)).toHaveLength(2);
    expect(html).toContain('data-charge="topUp" disabled');
  }
  const top = controls({ limit: 100, temporary: true, topUpFrom: 80 });
  expect(top).toContain('data-charge="cancel"');
  expect(top).not.toContain('aria-pressed="true"');
  expect(settings({ original: 95 })).toContain('data-charge="restore"');
});

test("a custom draft moves only the marker and never rounds to a native preset", () => {
  const c = { customMin: 20, levels: [80, 85, 90, 95, 100] } as BatteryCare;
  for (let n = 20; n <= 100; n++) expect(chargeTarget(c, String(n))).toBe(n);
  for (const value of ["19", "-1", "101", "0", "", "7e1", "7.5", " 75", "75%"]) expect(chargeTarget(c, value)).toBeNull();
  expect(chargeTarget({ ...c, customMin: 0 }, "75")).toBeNull();
  expect(controls({}, true, "75")).toContain('aria-invalid="true"');
  const draft = controls({ customMin: 20 }, true, "75");
  expect(draft).toContain("--level:65%;--target:75%;--start:20%");
  expect(draft).not.toContain("charge-saved");
  expect(draft).toContain('aria-valuetext="75%" min="20" max="100" step="1"');
  expect(draft).not.toMatch(/discard-charge|apply-charge|aria-expanded|charge-policy/);
  expect(draft).toContain('data-charge="topUp"');
  expect(controls({ customMin: 20, limit: 75, pending: true })).toContain(t("已保存，尚未确认系统执行此上限。"));
});

test("the submitted marker stays put across old samples until readback, and newer input wins", () => {
  const state = {
    snapshot: { battery: { externalPower: true, percent: 75 }, topCPU: [] },
    care: { customMin: 20, helper: "enabled", limit: 66, levels: [80, 100] },
    chargeBusy: true, writingLimit: 57,
  } as ChargePanelState;
  for (const n of [66, 57]) {
    state.care!.limit = n;
    const html = chargeControls(state);
    expect(html).toContain("--target:57%");
    expect(html.match(/value="57"/g)).toHaveLength(2);
    expect(html).not.toMatch(/apply-charge|discard-charge|charge-saved/);
  }
  state.chargeDraft = "73";
  expect(chargeControls(state)).toContain("--target:73%");
});

test("readback keeps queued edits but a change in the other window cancels stale writes", () => {
  const care = { customMin: 20, limit: 66, levels: [80, 100] } as BatteryCare;
  const state = { care, chargeDraft: "73", applyWhenIdle: true, writingLimit: 57 } as ChargePanelState;
  for (const limit of [66, 57]) {
    receiveChargePolicy(state, { ...care, limit });
    expect(state.chargeDraft).toBe("73");
    expect(state.applyWhenIdle).toBe(true);
  }
  receiveChargePolicy(state, { ...care, limit: 75 });
  expect(state.chargeDraft).toBeUndefined();
  expect(state.applyWhenIdle).toBe(false);
  expect(state.chargeError).toBe(t("系统充电策略已变化，请核对后重试。"));
  expect(state.care?.limit).toBe(75);
});

test("an accepted limit does not imply charging has stopped", () => {
  const state = {
    snapshot: { battery: { externalPower: true, charging: true, percent: 77 }, topCPU: [] },
    care: { customMin: 20, limit: 75, levels: [80, 100] },
  } as ChargePanelState;
  const hint = t("上限已设定，电池仍在充电。");
  expect(chargeControls(state)).toContain(hint);
  state.care!.pending = true;
  expect(chargeControls(state)).toContain(t("已保存，尚未确认系统执行此上限。"));
  state.care!.pending = false;
  state.snapshot.battery.charging = false;
  expect(chargeControls(state)).not.toContain(hint);
});

test("unavailable charge control keeps system settings and escapes native errors", () => {
  const html = controls({ levels: [], error: "PowerUI <bad>" });
  expect(html).not.toContain("data-limit=");
  expect(html).not.toContain("data-charge-input");
  expect(html).toContain("PowerUI &lt;bad&gt;");

  expect(html).toContain("charge-options");
  expect(settings({ levels: [] })).toContain("open-battery-settings");
});

test("battery to laptop flow follows measured current, including plugged-in discharge and idle", () => {
  const flow = (watts: number | null, externalPower = true) => powerFlow({ externalPower, watts, inputWatts: 27, systemWatts: 16 } as Battery);
  expect(flow(-13.05)).toContain("13.05 W");
  expect(flow(-10)).toContain("flow-link forward");
  expect(flow(10)).toContain("flow-link reverse");
  expect(flow(10)).toContain(t("电池充入"));
  expect(flow(0)).not.toContain(t("电池充入"));
  expect(flow(null)).toContain("<strong>—</strong>");
  expect(flow(-10, false)).not.toContain(t("电源输入"));
});

test("power management offers the same editor and top-up without a recursive settings link", () => {
  const html = chargeManagement({ snapshot: { battery: { percent: 65, externalPower: true, watts: -18.01 }, topCPU: [] }, care: { levels: [80, 85, 90, 95, 100], limit: 75, customMin: 20, helper: "enabled" }, menuBarDraft: ["battery"], alertDraft: { batteryHeat: true, charged: false }, preferences: {} } as ViewState);
  expect(html).toContain('data-metric="battery" aria-checked="true"');
  expect(html).toContain('data-action="toggle-alert-batteryHeat" aria-checked="true"');
  expect(html).toContain("toggle-alert-charged");
  expect(html).toContain('id="charge-management"');
  expect(html).toContain('data-charge-input="text"');
  expect(html).toContain('data-charge-input="slider"');
  expect(html).toContain('--level:65%;--target:75%;--start:20%');
  expect(html).toContain('data-charge="topUp"');
  expect(html).toContain("18.01 W");
  expect(html).not.toMatch(/data-action="charge-options"|apply-charge|discard-charge/);
  const top = settings({ limit: 100, temporary: true, topUpFrom: 75, customMin: 20 });
  expect(top).toContain('data-charge="cancel"');
  expect(top).toContain('--target:75%');
  expect(top.match(/data-charge-input="\w+"[^>]*disabled/g)).toHaveLength(2);
});

test("custom limits require setup only until the helper is approved", () => {
  const policy = { customMin: 20, original: 73 };
  for (const helper of ["off", "missing", "approval"]) {
    const html = controls({ ...policy, helper }, true, "75");
    expect(html.match(/data-action="enable-charge-helper"/g)).toHaveLength(1);
    expect(html).not.toContain('data-action="apply-charge"');
    expect(html).toContain(helper === "approval" ? t("前往批准") : t("启用助手"));
    expect(controls({ ...policy, helper }, true, "90")).not.toContain("enable-charge-helper");
  }
  const approved = controls({ ...policy, helper: "enabled" }, true, "75");
  expect(approved).not.toMatch(/apply-charge|enable-charge-helper|remove-charge-helper/);
  const management = settings({ ...policy, helper: "enabled" });
  expect(management).toContain('data-action="remove-charge-helper"');
  expect(management).toContain(t("应用内更新保留上限，正常退出恢复至 {{limit}}%。", { limit: 73 }));
  expect(controls({ ...policy, helper: "manual" }, true, "75")).not.toContain('data-action="enable-charge-helper"');
});
