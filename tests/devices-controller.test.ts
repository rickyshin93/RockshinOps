import { expect, test } from "bun:test";
import { createDevicesController, type DevicesPort } from "../src/devices-controller";
import type { DevicesViewState } from "../src/devices-view";
import type { DeviceState, DisplayControls } from "../src/mygo";

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

function deviceSnapshot(sequence: number, overrides?: Partial<DeviceState>): DeviceState {
  return {
    supported: true,
    sequence,
    updatedAt: "2026-04-20T00:00:00Z",
    wifi: { available: true, powered: true, connected: true, location: "allowed", interface: "en0", ssid: "Office", rssi: -55, error: "" },
    bluetooth: { available: true, powered: true, devices: [], error: "" },
    audio: { defaultId: "spkr-1", volume: 50, muted: false, volumeSettable: true, outputs: [], error: "" },
    usb: [],
    ...overrides,
  };
}

function makePort(overrides?: Partial<DevicesPort>): DevicesPort {
  return {
    devices: async () => deviceSnapshot(1),
    refreshDevices: async () => deviceSnapshot(2),
    displayControls: async () => ({ access: true, listening: true, error: "", items: [] }),
    setDisplayLevel: async () => ({ access: true, listening: true, error: "", items: [] }),
    scanWiFi: async () => [],
    deviceAction: async () => deviceSnapshot(2),
    openDeviceSettings: async () => {},
    ...overrides,
  };
}

test("a fresh first device sample wins over a later request for an older cached snapshot", async () => {
  const forced = deferred<DeviceState>(), cached = deferred<DeviceState>();
  const state: DevicesViewState = { devices: null };
  const displays: boolean[] = [];
  const ctrl = createDevicesController(makePort({
    refreshDevices: () => forced.promise,
    devices: () => cached.promise,
    displayControls: async force => {
      displays.push(force);
      return { access: true, listening: true, error: "", items: [] };
    },
  }), { state, isActive: () => true, canLoad: () => true, render() {} });

  const refresh = ctrl.load(true);
  const tick = ctrl.load();
  forced.resolve(deviceSnapshot(4));
  await refresh;
  cached.resolve(deviceSnapshot(3));
  await tick;

  expect(state.devices?.sequence).toBe(4);
  expect(displays).toEqual([true]);
});

test("a newer device poll cannot swallow a requested external-display refresh", async () => {
  for (const sequence of [2, 3]) {
    const forced = deferred<DeviceState>();
    const state: DevicesViewState = { devices: deviceSnapshot(1), displayError: "previous write failed" };
    const displays: boolean[] = [];
    const ctrl = createDevicesController(makePort({
      refreshDevices: () => forced.promise,
      devices: async () => deviceSnapshot(sequence),
      displayControls: async force => {
        displays.push(force);
        return { access: true, listening: true, error: "", items: [] };
      },
    }), { state, isActive: () => true, canLoad: () => true, render() {} });

    const refresh = ctrl.load(true);
    await ctrl.load();
    forced.resolve(deviceSnapshot(2));
    await refresh;

    expect(state.devices?.sequence).toBe(sequence);
    expect(displays).toEqual([false, true]);
    expect(state.displayError).toBe("");
  }
});

test("a cached poll cannot supersede an in-flight display refresh", async () => {
  const forced = deferred<DisplayControls>();
  const state: DevicesViewState = { displayError: "previous write failed" };
  const fresh = { access: true, listening: true, error: "", items: [] };
  const ctrl = createDevicesController(makePort({
    displayControls: force => force ? forced.promise : Promise.resolve({ ...fresh, access: false }),
  }), { state, isActive: () => true, canLoad: () => true, render() {} });

  const refresh = ctrl.loadDisplays(true);
  await ctrl.loadDisplays(false);
  forced.resolve(fresh);
  await refresh;
  expect(state.displays?.access).toBe(true);
  expect(state.displayError).toBe("");
});

test("leaving Devices discards uncommitted slider drafts but keeps the in-flight display write", async () => {
  const pending = deferred<DisplayControls>();
  const state: DevicesViewState = {};
  const ctrl = createDevicesController(makePort({ setDisplayLevel: () => pending.promise }), {
    state, isActive: () => false, canLoad: () => true, render() {},
  });
  ctrl.previewDisplay("display-a-brightness", 65);
  const write = ctrl.commitDisplay("display-a-brightness", "a", "brightness", 65);
  ctrl.previewDisplay("display-b-volume", 21);
  ctrl.previewDisplay("display-a-brightness", 70); // uncommitted drag of the slider being written
  ctrl.leave?.();
  expect([...state.displayDrafts!.entries()]).toEqual([["display-a-brightness", 65]]);
  pending.resolve({ access: true, listening: true, error: "", items: [] });
  await write;
  expect(state.displayDrafts?.size).toBe(0);
});

test("DDC display writes serialize and coalesce intermediate slider levels while preserving active drafts", async () => {
  const first = deferred<DisplayControls>();
  const calls: Array<{ id: string; control: string; value: number }> = [];
  const state: DevicesViewState = { devices: null, deviceBusy: "", deviceError: "", deviceNetworks: null, deviceVolumeDraft: null };
  const ctrl = createDevicesController(makePort({
    setDisplayLevel: (id, control, value) => {
      calls.push({ id, control, value });
      if (calls.length === 1) return first.promise;
      return Promise.resolve({ access: true, listening: true, error: "", items: [{ id, name: "LCD", brightness: value, brightnessError: "", volume: null, volumeError: "", audioOutput: "" }] });
    },
  }), { state, isActive: () => true, canLoad: () => true, render() {} });

  ctrl.previewDisplay("display-lcd-brightness", 40);
  const p = ctrl.commitDisplay("display-lcd-brightness", "lcd", "brightness", 40);
  // While 40 is writing, user drags to 60 then 85 — only 85 should be written after 40 finishes.
  ctrl.previewDisplay("display-lcd-brightness", 60);
  void ctrl.commitDisplay("display-lcd-brightness", "lcd", "brightness", 60);
  ctrl.previewDisplay("display-lcd-brightness", 85);
  void ctrl.commitDisplay("display-lcd-brightness", "lcd", "brightness", 85);

  first.resolve({ access: true, listening: true, error: "", items: [] });
  await p;

  expect(calls).toEqual([
    { id: "lcd", control: "brightness", value: 40 },
    { id: "lcd", control: "brightness", value: 85 },
  ]);
  expect(state.displayDrafts?.has("display-lcd-brightness")).toBe(false);
  expect(state.displays?.items[0]?.brightness).toBe(85);
});

test("audio volume writes queue latest value and clear draft if the default output switches", async () => {
  const first = deferred<DeviceState>();
  const calls: number[] = [];
  const state: DevicesViewState = { devices: deviceSnapshot(1), deviceBusy: "", deviceError: "", deviceNetworks: null, deviceVolumeDraft: null };
  const ctrl = createDevicesController(makePort({
    devices: async () => deviceSnapshot(3),
    deviceAction: (_action, _id, value) => {
      calls.push(value);
      if (calls.length === 1) return first.promise;
      return Promise.resolve(deviceSnapshot(2, { audio: { ...deviceSnapshot(2).audio, volume: value } }));
    },
  }), { state, isActive: () => true, canLoad: () => true, render() {} });

  ctrl.previewVolume("spkr-1", 30);
  const p = ctrl.action("volume", "spkr-1", 30);
  ctrl.previewVolume("spkr-1", 70);
  void ctrl.action("volume", "spkr-1", 70);
  ctrl.previewVolume("spkr-1", 90);
  void ctrl.action("volume", "spkr-1", 90);

  first.resolve(deviceSnapshot(2, { audio: { ...deviceSnapshot(2).audio, volume: 30 } }));
  await p;

  expect(calls).toEqual([30, 90]);
  expect(state.deviceVolumeDraft).toBeNull();
});

test("stale lower-sequence device snapshots are ignored and Wi-Fi scan clears when powered off", async () => {
  const state: DevicesViewState = {
    devices: deviceSnapshot(5),
    deviceBusy: "",
    deviceError: "",
    deviceNetworks: [{ ssid: "Lab", rssi: -60, security: "WPA3", current: true }],
    deviceVolumeDraft: null,
  };
  let response = deviceSnapshot(3);
  const ctrl = createDevicesController(makePort({ devices: async () => response }), { state, isActive: () => true, canLoad: () => true, render() {} });

  await ctrl.load(false);
  expect(state.devices?.sequence).toBe(5);
  expect(state.deviceNetworks).toHaveLength(1);

  response = deviceSnapshot(6, { wifi: { ...deviceSnapshot(6).wifi, powered: false } });
  await ctrl.load(false);
  expect(state.devices?.sequence).toBe(6);
  expect(state.deviceNetworks).toBeNull();
});
