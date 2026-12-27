import { expect, test } from "bun:test";
import { defaultPreferencesDraft, initialPreferencesState } from "../src/preferences-store";
import { devicesView } from "../src/devices-view";
import type { DeviceState } from "../src/mygo";
import { t } from "../src/i18n";
import { wifiSignalThresholds } from "../rockshinops.json";

const data: DeviceState = {
  supported: true, updatedAt: "2026-11-04T03:00:00Z", error: "",
  wifi: { available: true, powered: true, connected: true, interface: "en0", ssid: "", location: "notDetermined", signal: -55, noise: -100, rate: 286, channel: 52, band: "5 GHz", width: 20, phy: "Wi-Fi 6", security: "WPA2 Enterprise", source: "CoreWLAN" },
  bluetooth: { available: true, powered: true, authorization: "allowed", source: "IOBluetooth", devices: [{id:"paired-1",name:"<unsafe device>",kind:"audio",connected:true,battery:0}] },
  audio: { outputs: [{id:"speaker",name:"Mac speakers"}],defaultId:"speaker",volume:0,volumeSettable:true,error:"",source:"CoreAudio" },
};
function withIcons(run: () => void) {
  const previous = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try { run(); } finally { globalThis.document = previous; }
}
test("redacted SSID does not imply disconnection; genuine zero volume and battery remain visible", () => withIcons(() => {
  const html = devicesView({ devices: data });
  expect(html).toContain(t("Wi-Fi 已连接"));
  expect(html).not.toContain(t("Wi-Fi 未连接"));
  expect(html).toContain('data-device-action="location"');
  expect(html).toContain('value="0"');
  expect(html).toContain(`${t("电池")} 0%`);
  expect(html).toContain("&lt;unsafe device&gt;");
  expect(html).not.toContain("<unsafe device>");
}));
test("permission denial routes to settings, and unsupported software volume cannot be changed", () => withIcons(() => {
  const html = devicesView({devices:{...data,wifi:{...data.wifi,location:"denied"},bluetooth:{...data.bluetooth,authorization:"denied",devices:[]},audio:{...data.audio,volume:null,volumeSettable:false}}});
  expect(html).toContain('data-device-settings="location"');
  expect(html).toContain('data-device-settings="bluetoothPrivacy"');
  expect(html).not.toContain('data-device-action="location"');
  expect(html).toMatch(/data-device-volume="speaker" disabled/);
  expect(html).not.toContain('data-device-action="connect"');
}));
test("audio controls retain output identity and volume drafts; scanned names are escaped", () => withIcons(() => {
  const html = devicesView({devices:data,deviceNetworks:[{ssid:"Test <Network>",signal:-55,band:"5 GHz",channel:52,secure:true}],deviceVolumeDraft:25});
  expect(html).toContain('data-device-volume="speaker"');
  expect(html).toContain('data-row-key="volume-speaker"');
  expect(html).toContain('value="25"');
  expect(html).toContain('Test &lt;Network&gt;');
}));
test("native failures and unsupported platforms do not show plausible empty readings", () => withIcons(() => {
  const failed = devicesView({devices:{...data,error:"read failed"}});
  expect(failed).toContain("read failed"); expect(failed).not.toContain("286");
  const unsupported = devicesView({devices:{...data,supported:false}});
  expect(unsupported).toContain(t("当前平台暂不支持设备连接")); expect(unsupported).not.toContain('data-device-action=');
}));
test("Wi-Fi signal descriptions respect configured boundaries and unknown readings", () => withIcons(() => {
  const { strongDbm, fairDbm } = wifiSignalThresholds;
  expect(strongDbm).toBeGreaterThan(fairDbm);
  expect(strongDbm).toBeLessThan(0);
  const cases: [number | null, string][] = [[strongDbm, "信号强"], [strongDbm - 1, "信号一般"], [fairDbm, "信号一般"], [fairDbm - 1, "信号偏弱"], [null, "信号未知"]];
  for (const [signal, label] of cases) {
    const html = devicesView({ devices: { ...data, wifi: { ...data.wifi, signal } } });
    expect(html).toContain(`<strong>${t(label)}</strong>`);
    expect(html).toContain(`data-level="${signal == null ? 0 : signal >= strongDbm ? 3 : signal >= fairDbm ? 2 : 1}"`);
  }
}));
test("off or disconnected Wi-Fi does not present an old signal as current", () => withIcons(() => {
  for (const wifi of [{ ...data.wifi, connected: false }, { ...data.wifi, powered: false }, { ...data.wifi, available: false }]) {
    const html = devicesView({ devices: { ...data, wifi } });
    expect(html).not.toContain(`<strong>${t("信号强")}</strong>`);
    expect(html).not.toContain(`<small>${t("信号强")}</small>`);
  }
}));

const display = { id: "lcd-a", name: "<Office>", brightness: 0, brightnessError: "", volume: 43, volumeError: "", audioOutput: "hdmi" };
const displays = { access: false, listening: false, error: "", items: [display] };
test("display sliders keep their own identity and drafts without Accessibility access", () => withIcons(() => {
  const drafts = new Map([["display-lcd-b-brightness", 32]]);
  const prefs = initialPreferencesState({ preferences: { ...defaultPreferencesDraft(), displayKeys: true } });
  const html = devicesView({ devices: data, prefs, displayDrafts: drafts,
    displays: { ...displays, items: [display, { ...display, id: "lcd-b", volume: null, volumeError: "unsupported" }] } });
  expect(html).toContain('data-device-settings="accessibility"');
  expect(html).toContain("&lt;Office&gt;");
  expect(html).toMatch(/id="display-lcd-a-brightness"[^>]*value="0"/);
  expect(html).toMatch(/id="display-lcd-b-brightness"[^>]*value="32"/);
  expect(html).not.toContain('id="display-lcd-b-volume"');
  expect(html).toContain(t("不支持调节"));
  expect(html).not.toContain(t("当前声音输出"));
}));

test("fixed output reports DDC volume only for the matched CoreAudio UID", () => withIcons(() => {
  const audio = { ...data.audio, defaultId: "hdmi", volume: null, volumeSettable: false };
  const html = devicesView({ devices: { ...data, audio }, displays });
  expect(html).toContain("DDC/CI · " + t("音量 {{value}}%", { value: 43 }));
  expect(html).not.toContain('data-device-volume');
  expect(html).not.toContain('data-device-settings="accessibility"');
  const changed = devicesView({ devices: { ...data, audio: { ...audio, defaultId: "usb" } }, displays });
  expect(changed).toContain(t("音量未知"));
  expect(changed).not.toContain(t("当前声音输出"));
}));

test("an absent display or unavailable DDC transport hides sliders even during a drag", () => withIcons(() => {
  const displayDrafts = new Map([["display-lcd-a-brightness", 95], ["display-lcd-a-volume", 0]]);
  for (const items of [[], [{ ...display, brightness: null, volume: null, brightnessError: "unavailable", volumeError: "unavailable" }]]) {
    const html = devicesView({ devices: data, displays: { ...displays, items }, displayDrafts });
    expect(html).not.toContain("data-display-control");
    expect(html).toContain("DDC/CI");
  }
}));
