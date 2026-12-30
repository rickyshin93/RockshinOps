import { afterEach, beforeEach, expect, test } from "bun:test";
import { chargeControls, chargeManagement, type ChargePanelState, chargeTarget, powerFlow } from "../src/battery-care";
import { receiveChargePolicy } from "../src/charge-controller";
import type { Battery, BatteryCare } from "../src/mygo";
import { defaultPreferencesDraft, initialPreferencesState } from "../src/preferences-store";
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
    chargeDraft, care: { managementEnabled: true, limit: 80, levels: [80, 90, 100], ...partial },
  } as ChargePanelState;
  return chargeControls(state);
}

function settings(partial: Partial<BatteryCare>) {
  const prefs = initialPreferencesState({ preferences: { ...defaultPreferencesDraft(), chargeManagement: true } });
  return chargeManagement({ prefs, snapshot: { battery: { externalPower: true, percent: 65, watts: -18.01 }, topCPU: [] }, care: { managementEnabled: true, limit: 80, levels: [80, 90, 100], ...partial } } as ViewState);
}

test("turning management off removes writes and discards queued edits while keeping monitoring", () => {
  const state = {
    snapshot: { battery: { percent: 62, watts: -18.01 } },
    prefs: initialPreferencesState({ preferences: { ...defaultPreferencesDraft(), chargeManagement: false, menuBarItems: ["battery"] } }),
    care: { managementEnabled: true, limit: 80, levels: [80, 100], helper: "enabled", original: 95 },
    chargeDraft: "75", applyWhenIdle: true, chargeError: "stale",
  } as ViewState;
  const main = chargeManagement(state);
  expect(main).toContain('data-action="toggle-charge-management" aria-checked="false"');
  expect(main).not.toMatch(/data-metric="battery"|toggle-alert-/);
  receiveChargePolicy(state, { ...state.care!, managementEnabled: false });
  expect(state.chargeDraft).toBeUndefined();
  expect(state.applyWhenIdle).toBe(false);
  expect(state.chargeError).toBe("");
  const popup = chargeControls({ ...state, snapshot: state.snapshot! });
  for (const html of [main, popup]) {
    expect(html).toContain("18.01 W");
    expect(html).toContain("charge-activity");
    expect(html).not.toMatch(/data-charge[=-]|data-action="charge-options"|charge-helper|charge-edit-hint|macOS 电池设置|stale/);
  }
});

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

test("the macOS flyout switches actions with power and keeps the battery policy separate from charging", () => {
  const panel = {
    snapshot: { battery: { externalPower: false, percent: 47 }, lowPower: false },
    care: { managementEnabled: true, limit: 75, levels: [75, 100], helper: "enabled" },
  } as ChargePanelState;
  const off = chargeControls(panel);
  expect(off).toContain('role="switch" aria-checked="false"');
  expect(off).not.toContain('data-charge="topUp"');
  panel.snapshot.lowPower = true;
  expect(chargeControls(panel)).toContain('data-low-power="true"');
  expect(chargeControls(panel, false)).not.toContain('role="switch"');
  panel.snapshot.battery.externalPower = true;
  expect(chargeControls(panel)).toContain('data-charge="topUp"');
  expect(chargeControls(panel)).not.toContain('role="switch"');
  panel.snapshot.battery.externalPower = false;
  panel.care!.managementEnabled = false;
  const monitor = chargeControls(panel);
  expect(monitor).toContain('role="switch" aria-checked="true"');
  expect(monitor).not.toContain('data-charge-input');
});

test("an unplugged panel keeps both Low Power Mode and a pending restore action", () => {
  for (const helper of ["offline", "enabled"]) {
    const html = chargeControls({
      snapshot: { battery: { externalPower: false, percent: 47 }, lowPower: false },
      care: { managementEnabled: true, backend: "powerui", limit: 100, temporary: true, topUpFrom: 75, levels: [80, 100], customMin: 20, helper },
    } as ChargePanelState);
    expect(html).toContain('data-action="toggle-battery-low-power"');
    expect(html).toContain(helper === "offline" ? 'data-charge="authorize"' : 'data-charge="cancel"');
    expect(html).not.toContain('data-charge="topUp"');
  }
});

test("Power management can remove a registered helper even without custom limits or charge management", () => {
  for (const helper of ["enabled", "approval", "offline"]) {
    expect(settings({ customMin: 0, helper })).toContain('data-action="remove-charge-helper"');
    const html = chargeManagement({
      preferences: { chargeManagement: false }, snapshot: { battery: { present: true, percent: 65 } },
      care: { managementEnabled: false, helper }, chargeError: "Removal denied",
    } as ViewState);
    expect(html).toContain('data-action="remove-charge-helper"');
    expect(html).toContain("Removal denied");
    expect(html).not.toMatch(/enable-charge-helper|data-charge-input|data-charge=/);
  }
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
    care: { managementEnabled: true, customMin: 20, helper: "enabled", limit: 66, levels: [80, 100] },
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
  const care = { managementEnabled: true, customMin: 20, limit: 66, levels: [80, 100] } as BatteryCare;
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

test("delayed approval never applies a stale or canceled target", () => {
  const care = { managementEnabled: true, backend: "powerui", helper: "approval", limit: 75, levels: [80, 100] } as BatteryCare;
  for (const change of [{ limit: 74 }, { conflict: true }, { temporary: true }, { helperRecovery: true }, { backend: "smc-firmware" }, { error: "read failed" }, { helper: "off" }]) {
    const state = { care, chargeDraft: "78", afterHelperApproval: () => { throw Error("stale write"); } } as ChargePanelState;
    receiveChargePolicy(state, { ...care, helper: "enabled", ...change });
    expect(state.chargeDraft).toBeUndefined();
    expect(state.afterHelperApproval).toBeUndefined();
    receiveChargePolicy(state, { ...care, helper: "enabled" });
  }
});

test("89% remains the user's limit during a delayed restart or an active macOS hold at 80%", () => {
  const state = {
    snapshot: { battery: { externalPower: true, charging: false, percent: 73, watts: -21.29 } },
    care: { managementEnabled: true, backend: "powerui", customMin: 20, limit: 89, levels: [80, 100], optimizedLimit: 80 },
  } as ChargePanelState;
  const waiting = t("上限已设为 {{limit}}%，等待系统恢复充电。", { limit: 89 });
  const hold = t("macOS 优化充电在 {{held}}% 暂停，手动上限仍为 {{limit}}%。", { held: 80, limit: 89 });
  const b = state.snapshot.battery;
  expect(chargeControls(state)).toContain(waiting);
  state.care!.pending = true;
  expect(chargeControls(state)).not.toContain(waiting);
  state.care!.pending = false;
  b.charging = true;
  expect(chargeControls(state)).not.toContain(waiting);
  b.percent = 80;
  expect(chargeControls(state)).not.toContain(hold);
  b.charging = false;
  b.watts = 0;
  expect(chargeControls(state)).toContain(hold);
  expect(chargeControls(state, false)).toContain(hold);
  expect(chargeControls(state)).not.toContain(waiting);
  b.externalPower = false;
  expect(chargeControls(state)).not.toContain(hold);
  b.externalPower = true;
  state.care!.limit = 80;
  expect(chargeControls(state)).not.toContain(hold);
  expect(chargeControls(state)).not.toContain(waiting);
});

test("an accepted limit does not imply charging has stopped", () => {
  const state = {
    snapshot: { battery: { externalPower: true, charging: true, percent: 77 }, topCPU: [] },
    care: { managementEnabled: true, customMin: 20, limit: 75, levels: [80, 100] },
  } as ChargePanelState;
  const hint = t("上限已设定，电池仍在充电。");
  expect(chargeControls(state)).toContain(hint);
  state.care!.pending = true;
  expect(chargeControls(state)).toContain(t("已保存，尚未确认系统执行此上限。"));
  state.care!.pending = false;
  state.snapshot.battery.charging = false;
  expect(chargeControls(state)).not.toContain(hint);
});

test("the panel and Energy distinguish policy readback from an actual stop", () => {
  const state = {
    snapshot: { battery: { externalPower: true, charging: true, percent: 76 } },
    care: { managementEnabled: true, backend: "powerui", customMin: 20, limit: 75, levels: [80, 100], pending: true, helper: "enabled" },
  } as ChargePanelState;
  const stopped = t("限充已生效，电池已停止充电。");
  for (const popup of [true, false]) {
    const care = state.care!;
    Object.assign(care, { pending: true, limitRegistered: false, error: "" });
    state.snapshot.battery.charging = true;
    expect(chargeControls(state, popup)).toContain(t("已保存，尚未确认系统执行此上限。"));
    care.limitRegistered = true;
    expect(chargeControls(state, popup)).toContain(t("上限已设定，电池仍在充电。"));
    expect(chargeControls(state, popup)).not.toContain(stopped);
    state.snapshot.battery.charging = false;
    care.pending = false;
    expect(chargeControls(state, popup)).toContain(stopped);
    care.error = "policy failed";
    expect(chargeControls(state, popup)).not.toContain(stopped);
  }
});

test("unavailable charge control keeps system settings and escapes native errors", () => {
  const html = controls({ levels: [], error: "PowerUI <bad>" });
  expect(html).not.toContain("data-limit=");
  expect(html).not.toContain("data-charge-input");
  expect(html).toContain("PowerUI &lt;bad&gt;");

  expect(html).toContain("charge-options");
  expect(settings({ levels: [] })).toContain("open-battery-settings");
});

test("AC splits measured input between the battery and Mac without substituting adapter capacity or summing readings", () => {
  const html = powerFlow({ externalPower: true, adapterWatts: 140, inputWatts: 136.1, watts: 61.23, systemWatts: 74.64 } as Battery);
  expect(html).toContain(t("电源输入"));
  expect(html).toContain("136 W");
  expect(html).not.toContain("140 W");
  expect(html).toContain(t("电池充入"));
  expect(html).toContain("61.23 W");
  expect(html).toContain(t("系统负载"));
  expect(html).toContain("74.64 W");
  expect(html.match(/flow-link active/g)).toHaveLength(2);
});

test("the two branches share 120 points by watts and leave space for both icons", () => {
  const upper = (watts: number | null, systemWatts: number | null) => {
    const html = powerFlow({ externalPower: true, watts, systemWatts } as Battery);
    return Number(html.match(/--upper:(\d+)px/)?.[1]);
  };
  expect(upper(90, 30)).toBe(80);
  expect(upper(30, 90)).toBe(40);
  expect(upper(45, 15)).toBe(80);
  expect(upper(26, null)).toBe(60);
});

test("plugged-in discharge feeds the Mac from two sources, unplugging removes the AC reading", () => {
  const b = { externalPower: true, watts: -13.05, inputWatts: 27, systemWatts: 41.1 } as Battery;
  const combined = powerFlow(b);
  expect(combined).toContain("flow-merge");
  expect(combined).toContain("--upper:46px");
  expect(combined).toContain(t("电池输出"));
  expect(combined).toContain("13.05 W");
  expect(combined).toContain("27.00 W");
  expect(combined).toContain("41 W");
  const unplugged = powerFlow({ ...b, externalPower: false });
  expect(unplugged).toContain("13.05 W");
  expect(unplugged).not.toContain(t("电源输入"));
  expect(unplugged).not.toContain("27.00 W");
});

test("charging and app energy are independent of the CPU ranking and watt readings", () => {
  const state = {
    snapshot: {
      battery: { externalPower: true, percent: 57, charging: true, watts: 61.23 },
      topCPU: [{ name: "CPU only", cpuReady: true, cpu: 142 }],
    },
    care: { managementEnabled: true, customMin: 20, limit: 75, levels: [80, 100], energy: {
      source: "macOS SystemStats", error: "", apps: [
        { name: "Test <App>", path: "/Applications/Test App.app", impact: 40001.3 },
        { name: "Second", path: "/Applications/Second.app", impact: 25000 },
      ],
    } },
  } as ChargePanelState;
  const html = chargeControls(state);
  expect(html).toContain('data-charging="true"');
  expect(html).toContain(t("高功耗："));
  expect(html).toContain("Test &lt;App&gt;");
  expect(html).toContain("macOS SystemStats");
  expect(html).toContain("40001");
  expect(html).not.toContain("40001 W");
  expect(html).toContain("appicon://localhost/?path=%2FApplications%2FTest%20App.app");
  expect(html).toContain("Second");
  expect(html).not.toContain("CPU only");
  state.snapshot.battery.charging = false;
  state.care!.energy!.apps = [];
  const paused = chargeControls(state);
  expect(paused).toContain('data-charging="false"');
  expect(paused).toContain("61.23 W");
  expect(paused).toContain(t("没有高功耗的应用程序"));
  state.care!.energy!.error = "unavailable <source>";
  expect(chargeControls(state)).toContain(t("无法读取应用能耗"));
  expect(chargeControls(state)).toContain("unavailable &lt;source&gt;");
  expect(chargeControls(state)).not.toContain(t("没有高功耗的应用程序"));
  state.care!.energy = null;
  expect(chargeControls(state)).toContain(t("正在读取应用能耗…"));
});

test("energy thresholds are accessible in power management and stay out of the popup", () => {
  const state = {
    snapshot: { battery: { percent: 75 } }, care: { managementEnabled: true, levels: [80, 100], limit: 80 },
    prefs: initialPreferencesState({
      preferences: { ...defaultPreferencesDraft(), chargeManagement: true, energyThreshold: 1 },
      draft: { ...defaultPreferencesDraft(), chargeManagement: true, energyThreshold: 2 },
    }),
  } as ViewState;
  const html = chargeManagement(state);
  expect(html.match(/class="charge-activity"/g)).toHaveLength(1);
  expect(html).toMatch(/class="charge-options">\s*<div class="charge-activity"/);
  expect(html.match(/data-energy-threshold=/g)).toHaveLength(3);
  expect(html).toMatch(/data-energy-threshold="2"[^>]*aria-pressed="true"/);
  expect(chargeControls({ ...state, snapshot: state.snapshot! })).not.toContain("data-energy-threshold");
});

test("missing readings keep their placeholders", () => {
  const missing = powerFlow({ externalPower: true, adapterWatts: 140, watts: null, inputWatts: null, systemWatts: null } as Battery);
  expect(missing.match(/<strong>—<\/strong>/g)).toHaveLength(3);
  expect(missing).not.toContain("flow-link active");
  expect(missing).not.toContain("140 W");
});

test("the idle battery branch disappears while the adapter powers the Mac", () => {
  for (const watts of [0, -0.004, 0.001]) {
    const html = powerFlow({ externalPower: true, watts, inputWatts: 53, systemWatts: 52.58 } as Battery);
    expect(html).toContain("flow-single");
    expect(html).toContain('data-device="plug"');
    expect(html).toContain('data-device="laptop"');
    expect(html).toContain("53 W");
    expect(html).toContain("52.58 W");
    expect(html).not.toContain("0.00 W");
    expect(html).not.toContain('data-device="battery');
    expect(html.match(/flow-link active/g)).toHaveLength(1);
  }
});

test("a single live path keeps its direction, including low power", () => {
  const onAC = { externalPower: true, inputWatts: 14, systemWatts: 0, watts: 0.01 } as Battery;
  const charging = powerFlow(onAC);
  expect(charging).toContain("flow-single");
  expect(charging).toContain("0.01 W");
  expect(charging).toContain('data-device="battery-charging"');
  expect(charging).not.toContain('data-device="laptop"');
  const draining = powerFlow({ ...onAC, watts: -5, inputWatts: 0, systemWatts: 5 });
  expect(draining).toContain("flow-single");
  expect(draining).toContain(t("电池输出"));
  expect(draining).not.toContain('data-device="plug"');
  expect(powerFlow({ ...onAC, watts: 0, inputWatts: 0 })).toBe("");
  expect(powerFlow({ ...onAC, externalPower: false, watts: 0 })).toBe("");
});

test("power management offers the same editor and top-up without a recursive settings link", () => {
  const prefs = initialPreferencesState({
    preferences: { ...defaultPreferencesDraft(), chargeManagement: true, menuBarItems: ["battery"], alerts: { ...defaultPreferencesDraft().alerts, batteryHeat: true, charged: false } },
  });
  const html = chargeManagement({ snapshot: { battery: { percent: 65, externalPower: true, watts: -18.01 }, topCPU: [] }, care: { managementEnabled: true, levels: [80, 85, 90, 95, 100], limit: 75, customMin: 20, helper: "enabled" }, prefs } as ViewState);
  expect(html).not.toMatch(/data-metric="battery"|toggle-alert-/);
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
    if (helper === "off") expect(html).toContain(t("启用助手后才会应用新上限，当前上限仍为 {{limit}}%。", { limit: 80 }));
    expect(controls({ ...policy, helper }, true, "90")).not.toContain("enable-charge-helper");
  }
  const approved = controls({ ...policy, helper: "enabled" }, true, "75");
  expect(approved).not.toMatch(/apply-charge|enable-charge-helper|remove-charge-helper/);
  const management = settings({ ...policy, helper: "enabled" });
  expect(management).toContain('data-action="remove-charge-helper"');
  expect(management).toContain(t("退出时恢复至 {{limit}}%，下次启动时重新应用当前上限。", { limit: 73 }));
  expect(controls({ ...policy, helper: "manual" }, true, "75")).not.toContain('data-action="enable-charge-helper"');
});

test("a registered but unreachable charge helper offers repair without hiding removal or system presets", () => {
  const policy = { customMin: 20, helper: "offline" };
  const main = settings(policy);
  expect(main).not.toContain(t("限充助手已启用，按需运行"));
  expect(main).toContain('data-action="remove-charge-helper"');
  expect(main).toContain('data-limit="90"');
  for (const html of [main, controls(policy), controls(policy, true, "75"), controls({ ...policy, backend: "smc-inhibit" })]) {
    expect(html.match(/data-action="enable-charge-helper"/g)).toHaveLength(1);
    expect(html).toContain(t("修复助手"));
    expect(html).not.toContain(t("启用助手后才会应用新上限，当前上限仍为 {{limit}}%。", { limit: 80 }));
  }
  expect(controls({ ...policy, topUpFrom: 75, temporary: true, limit: 100 })).toContain(t("修复助手"));
});

test("an unconfirmed helper write shows the system reading and keeps repair available without another write", () => {
  const policy = { backend: "powerui", helper: "offline", helperRecovery: true, customMin: 20, limit: 100,
    error: t("上次限充操作尚未确认，请先恢复助手连接。") };
  for (const html of [settings(policy), controls(policy, true, "76")]) {
    expect(html).toContain('data-action="enable-charge-helper"');
    expect(html).toMatch(/data-charge-input="text"[^>]*value="100"[^>]*disabled/);
    expect(html).toMatch(/data-charge-input="slider"[^>]*disabled/);
    expect(html).not.toContain('data-charge="authorize"');
    expect(html).not.toContain('data-action="remove-charge-helper"');
    expect(html).toContain(policy.error);
  }
  const state = { care: { ...policy, helperRecovery: false, managementEnabled: true, levels: [80, 100] },
    chargeDraft: "76", applyWhenIdle: true, writingLimit: 75, chargeError: "CallError: timeout" } as ChargePanelState;
  receiveChargePolicy(state, { ...state.care!, helperRecovery: true });
  expect(state.chargeError).toBe("");
  state.chargeError = "Repair failed";
  receiveChargePolicy(state, state.care);
  expect(state.chargeError).toBe("Repair failed");
  expect(state.chargeDraft).toBeUndefined();
  expect(state.applyWhenIdle).toBe(false);
  expect(controls({ ...policy, helper: "approval" })).toContain(t("前往批准"));
  expect(controls({ ...policy, helper: "missing" })).toContain(t("启用助手"));
});

test("one-time approval is offered only for custom PowerUI limits on an unreachable service", () => {
  const c = { backend: "powerui", customMin: 20, helper: "offline" };
  expect(controls(c, true, "75")).toContain('data-charge="authorize" data-limit="75"');
  expect(controls({ ...c, temporary: true, topUpFrom: 73, limit: 100 })).toContain('data-charge="authorize" data-limit="73"');
  expect(settings({ ...c, original: 66 })).toContain('data-charge="authorize" data-limit="66"');
  for (const helper of ["enabled", "off", "missing", "approval"]) {
    expect(controls({ ...c, helper }, true, "75")).not.toContain('data-charge="authorize"');
  }
  for (const backend of ["smc-firmware", "smc-inhibit"]) {
    expect(controls({ ...c, backend }, true, "75")).not.toContain('data-charge="authorize"');
  }
  for (const draft of [undefined, "19", "90"]) expect(controls(c, true, draft)).not.toContain('data-charge="authorize"');
});

test("SMC backends require helper approval for every limit including presets", () => {
  for (const backend of ["smc-firmware", "smc-inhibit"] as const) {
    const html = controls({ backend, customMin: 20, helper: "off", limit: 100 });
    expect(html).toContain('data-action="enable-charge-helper"');
    expect(html).toContain(t("此 Mac 通过硬件限充，首次使用需批准助手，之后按需启动。"));
    const approved = controls({ backend, customMin: 20, helper: "enabled", limit: 80 });
    expect(approved).not.toContain('data-action="enable-charge-helper"');
    expect(approved).toContain('data-charge="topUp"');
  }
});

test("pending custom top-up offers a usable recovery action on battery and AC", () => {
  const policy = { backend: "powerui", temporary: true, topUpFrom: 75, original: 100, limit: 100, customMin: 20 };
  for (const helper of ["off", "approval", "missing"]) {
    const pending = { ...policy, helper };
    for (const html of [controls(pending), controls(pending, false), settings(pending)]) {
      expect(html.match(/data-action="enable-charge-helper"/g)).toHaveLength(1);
      expect(html).not.toContain('data-charge="cancel"');
    }
    expect(controls({ ...pending, topUpFrom: 80 })).toContain('data-charge="cancel"');
  }
  expect(settings({ ...policy, helper: "enabled" })).not.toContain('data-action="remove-charge-helper"');
  expect(controls({ ...policy, helper: "enabled" })).toContain('data-charge="cancel"');
});

test("a confirmed return to the top-up target clears a stale resume error", () => {
  const state = {
    chargeError: "Resume failed",
    care: { managementEnabled: true, limit: 100, temporary: true, topUpFrom: 75, levels: [80, 100] },
  } as ChargePanelState;
  receiveChargePolicy(state, { ...state.care!, temporary: false, topUpFrom: 0, limit: 75 });
  expect(state.chargeError).toBe("");
});
