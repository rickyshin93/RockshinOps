import type { DevicesViewState } from "./devices-view";
import { t } from "./i18n";
import type { DeviceState, DisplayControls, WiFiNetwork } from "./mygo";
import type { PageController } from "./page-controller";
import { singleFlight } from "./single-flight";

export interface DevicesPort {
  devices(): Promise<DeviceState>;
  refreshDevices(): Promise<DeviceState>;
  displayControls(force: boolean): Promise<DisplayControls>;
  setDisplayLevel(id: string, control: string, value: number): Promise<DisplayControls>;
  scanWiFi(): Promise<WiFiNetwork[]>;
  deviceAction(action: string, id: string, value: number): Promise<DeviceState>;
  openDeviceSettings(section: string): Promise<void>;
}

export interface DevicesHost {
  state: DevicesViewState;
  isActive(): boolean;
  canLoad(): boolean;
  render(): void;
}

export interface DevicesController extends PageController {
  load(force?: boolean): Promise<void>;
  loadDisplays(force: boolean): Promise<void>;
  action(action: string, id: string, value?: number): Promise<void>;
  previewDisplay(key: string, value: number): void;
  commitDisplay(key: string, id: string, control: string, value: number): Promise<void>;
  previewVolume(target: string, value: number): void;
  openSettings(section: string): Promise<void>;
}

function showDisplayDraft(slider: HTMLInputElement) {
  const label = `${slider.value}%`;
  const output = slider.parentElement?.querySelector("output");
  if (output && output.textContent !== label) output.textContent = label;
  slider.setAttribute("aria-valuetext", label);
}

export function createDevicesController(port: DevicesPort, host: DevicesHost): DevicesController {
  const { state } = host;
  const readDeviceState = singleFlight(() => port.devices());
  const refreshDeviceState = singleFlight(async () => {
    const devices = await port.refreshDevices();
    // A newer device snapshot does not include the separate DDC/CI refresh.
    if (devices.supported) void loadDisplays(true);
    return devices;
  });
  const displayWrites = new Map<string, { id: string; control: string; value: number }>();
  const displayDrafts = new Map<string, number>();
  state.displayDrafts = displayDrafts;

  let displayRequest = 0;
  let forcedDisplayRequest: number | undefined;
  let writingDisplay = false;
  let activeDisplayWrite: { key: string; value: number } | null = null;
  let deviceReadRequest = 0;
  let deviceVolumeRevision = 0;
  let queuedVolume: { id: string; value: number; revision: number } | null = null;

  function renderIfActive() {
    if (host.isActive()) host.render();
  }

  function applyDeviceState(next: DeviceState) {
    if (state.devices && next.sequence < state.devices.sequence) return false;
    state.devices = next;
    if (state.deviceVolumeTarget && (state.deviceVolumeTarget !== next.audio.defaultId || !next.audio.volumeSettable || next.audio.volume == null)) {
      state.deviceVolumeDraft = null;
      state.deviceVolumeTarget = null;
      queuedVolume = null;
    }
    if (next.wifi.location !== "allowed" || !next.wifi.powered) {
      state.deviceNetworks = null;
      state.deviceScanAt = undefined;
      state.deviceScanError = "";
    }
    return true;
  }

  async function loadDisplays(force: boolean): Promise<void> {
    if (writingDisplay || (!force && forcedDisplayRequest === displayRequest)) return;
    const request = ++displayRequest;
    if (force) forcedDisplayRequest = request;
    try {
      const displays = await port.displayControls(force);
      if (request !== displayRequest) return;
      state.displays = displays;
      state.displayReadFailed = false;
      if (force) state.displayError = "";
    } catch {
      if (request !== displayRequest) return;
      state.displays = undefined;
      state.displayReadFailed = true;
    }
    forcedDisplayRequest = undefined;
    renderIfActive();
  }

  function previewDisplay(key: string, value: number) {
    displayRequest++;
    displayDrafts.set(key, value);
  }

  async function commitDisplay(key: string, id: string, control: string, value: number): Promise<void> {
    displayRequest++;
    displayWrites.set(key, { id, control, value });
    if (writingDisplay) return;
    writingDisplay = true;
    state.displayError = "";
    while (displayWrites.size) {
      const [writeKey, change] = displayWrites.entries().next().value!;
      displayWrites.delete(writeKey);
      activeDisplayWrite = { key: writeKey, value: change.value };
      try {
        state.displays = await port.setDisplayLevel(change.id, change.control, change.value);
      } catch {
        state.displayError = t("调节失败，请检查显示器连接和 DDC/CI 设置后刷新。");
      }
      activeDisplayWrite = null;
      if (displayDrafts.get(writeKey) === change.value && !displayWrites.has(writeKey)) {
        displayDrafts.delete(writeKey);
      }
    }
    writingDisplay = false;
    if (state.displayError) void loadDisplays(false);
    renderIfActive();
  }

  async function load(force = false): Promise<void> {
    if (state.deviceBusy) return;
    const request = ++deviceReadRequest;
    try {
      const devices = force ? await refreshDeviceState() : await readDeviceState();
      // Forced reads and cached snapshots may finish in a different order from their requests.
      if (request !== deviceReadRequest && devices.sequence === state.devices?.sequence) return;
      if (!applyDeviceState(devices)) return;
      if (devices.supported && !force) void loadDisplays(false);
      state.deviceReadError = "";
    } catch (reason) {
      if (request !== deviceReadRequest) return;
      state.deviceReadError = String(reason);
    }
    renderIfActive();
  }

  function previewVolume(target: string, value: number) {
    deviceVolumeRevision++;
    state.deviceVolumeTarget ??= target;
    state.deviceVolumeDraft = value;
  }

  async function action(kind: string, id: string, value = 0, volumeRevision = deviceVolumeRevision): Promise<void> {
    if (state.deviceBusy) {
      if (kind === "volume" && state.deviceBusy.startsWith("volume:")) {
        queuedVolume = { id, value, revision: volumeRevision };
      }
      return;
    }
    state.deviceBusy = `${kind}:${id}`;
    state.deviceError = "";
    state.deviceMessage = "";
    host.render();
    try {
      if (kind === "scan") {
        state.deviceScanError = "";
        const networks = await port.scanWiFi();
        const wifi = state.devices?.wifi;
        if (!wifi?.powered || wifi.location !== "allowed") return;
        state.deviceNetworks = networks;
        state.deviceScanAt = new Date().toISOString();
      } else {
        applyDeviceState(await port.deviceAction(kind, id, value));
        if (kind === "connect" || kind === "disconnect") {
          state.deviceMessage = t("请求已发送，连接状态以系统更新为准。");
        }
      }
    } catch (reason) {
      if (kind === "scan") state.deviceScanError = String(reason);
      else state.deviceError = String(reason);
    } finally {
      state.deviceBusy = "";
      const nextVolume = queuedVolume;
      queuedVolume = null;
      if (nextVolume) {
        await action("volume", nextVolume.id, nextVolume.value, nextVolume.revision);
      } else {
        if (volumeRevision === deviceVolumeRevision) {
          state.deviceVolumeDraft = null;
          state.deviceVolumeTarget = null;
        }
        host.render();
        if (kind !== "scan") void load(kind === "output");
      }
    }
  }

  async function openSettings(section: string): Promise<void> {
    try {
      await port.openDeviceSettings(section);
    } catch (reason) {
      state.deviceError = String(reason);
      host.render();
    }
  }

  return {
    id: "devices",
    load,
    loadDisplays,
    action: (kind, id, value) => action(kind, id, value),
    previewDisplay,
    commitDisplay,
    previewVolume,
    openSettings,

    async enter() {
      if (host.canLoad()) await load();
    },

    leave() {
      // Committed levels keep their drafts until written so returning mid-write does not jump back;
      // an uncommitted drag of the slider being written falls back to the level in flight.
      for (const key of displayDrafts.keys()) {
        const queued = displayWrites.get(key)?.value ?? (activeDisplayWrite?.key === key ? activeDisplayWrite.value : undefined);
        if (queued === undefined) displayDrafts.delete(key);
        else displayDrafts.set(key, queued);
      }
      state.deviceVolumeDraft = null;
      state.deviceVolumeTarget = null;
    },

    onFocus() {
      void load(true);
    },

    onAfterRender(body) {
      for (const key of displayDrafts.keys()) {
        if (!document.getElementById(key)) displayDrafts.delete(key);
      }
      for (const slider of body.querySelectorAll<HTMLInputElement>("[data-display-control]")) {
        if (!displayDrafts.has(slider.id)) {
          slider.value = slider.defaultValue;
          showDisplayDraft(slider);
        }
      }
      if (state.deviceVolumeDraft == null) {
        const slider = document.getElementById("device-volume") as HTMLInputElement | null;
        if (slider) slider.value = String(Math.round(state.devices?.audio.volume ?? 0));
      }
    },

    onClick(button) {
      if (button.dataset.deviceAction) {
        void action(button.dataset.deviceAction, button.dataset.deviceId || "");
        return true;
      }
      if (button.dataset.deviceSettings) {
        void openSettings(button.dataset.deviceSettings);
        return true;
      }
      return false;
    },

    onInput(slider) {
      if (slider.dataset.displayControl) {
        previewDisplay(slider.id, Number(slider.value));
        showDisplayDraft(slider);
        return true;
      }
      if (!slider.hasAttribute("data-device-volume")) return false;
      previewVolume(slider.dataset.deviceVolume!, Number(slider.value));
      const label = `${slider.value}%`;
      const valueEl = document.getElementById("device-volume-value");
      if (valueEl) valueEl.textContent = label;
      slider.setAttribute("aria-valuetext", label);
      return true;
    },

    onChange(slider) {
      if (slider.dataset.displayControl) {
        void commitDisplay(slider.id, slider.dataset.displayId!, slider.dataset.displayControl, Number(slider.value));
        return true;
      }
      if (slider.hasAttribute("data-device-volume")) {
        void action("volume", slider.dataset.deviceVolume!, Number(slider.value));
        return true;
      }
      return false;
    },
  };
}
