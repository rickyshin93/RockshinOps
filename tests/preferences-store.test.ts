import { afterEach, expect, test } from "bun:test";
import { defaultAlerts, defaultBatteryIcon } from "../rockshinops.json";
import { i18n } from "../src/i18n";
import type { LauncherSettings, MenuBarPreview, Preferences, Snapshot, StartupSettings, Trend } from "../src/mygo";
import { createPreferencesStore, type PreferencesPort } from "../src/preferences-store";
import { createSnapshotCoordinator } from "../src/snapshot-sync";
import { hasBatteryPowerReading, settingsBatteryAvailabilityChanged, type Page } from "../src/views";

afterEach(async () => { await i18n.changeLanguage("en"); });

function basePreferences(overrides?: Partial<Preferences>): Preferences {
  return {
    language: "zh",
    chargeManagement: false,
    energyThreshold: 1,
    batteryIcon: { ...defaultBatteryIcon },
    menuBarItems: ["disk"],
    displayKeys: false,
    updateUseSystemProxy: false,
    sidebarTools: { calculator: true, clipboard: true },
    alerts: { ...defaultAlerts },
    ...overrides,
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

function makePort(overrides?: Partial<PreferencesPort>): PreferencesPort {
  const saved = basePreferences();
  return {
    loadPreferences: async () => saved,
    savePreferences: async next => next,
    menuBarPreview: async () => ({ text: "100 GB", image: "" }),
    alertError: async () => "",
    startupSettings: async () => ({ enabled: true, available: true, error: "" }),
    setOpenAtLogin: async enabled => ({ enabled, available: true, error: "" }),
    launcherSettings: async () => ({
      enabled: true, files: true, weChat: false, shortcut: "Alt+Space",
      appearance: { theme: "frost", width: "normal", fontSize: "normal", radius: "normal", separation: "normal" },
      spotlightConflict: false, indexing: false, fileCount: 10, error: "",
    }),
    setLauncher: async (enabled, files, shortcut) => ({
      enabled, files, weChat: false, shortcut,
      appearance: { theme: "frost", width: "normal", fontSize: "normal", radius: "normal", separation: "normal" },
      spotlightConflict: false, indexing: false, fileCount: 10, error: "",
    }),
    setLauncherWeChat: async weChat => ({
      enabled: true, files: true, weChat, shortcut: "Alt+Space",
      appearance: { theme: "frost", width: "normal", fontSize: "normal", radius: "normal", separation: "normal" },
      spotlightConflict: false, indexing: false, fileCount: 10, error: "",
    }),
    setLauncherAppearance: async appearance => ({
      enabled: true, files: true, weChat: false, shortcut: "Alt+Space",
      appearance, spotlightConflict: false, indexing: false, fileCount: 10, error: "",
    }),
    openShortcutSettings: async () => {},
    ...overrides,
  };
}

test("serialized save loop coalesces edits made while a write is in flight", async () => {
  const saved = basePreferences();
  const firstWrite = deferred<Preferences>();
  const writes: Preferences[] = [];
  const store = createPreferencesStore(makePort({
    loadPreferences: async () => saved,
    savePreferences: next => {
      writes.push(structuredClone(next));
      if (writes.length === 1) return firstWrite.promise;
      return Promise.resolve(next);
    },
  }));

  await store.load();
  const pending = store.toggleAlert("cpu");
  expect(store.get().preferencesBusy).toBe(true);
  expect(writes).toHaveLength(1);
  expect(writes[0]!.alerts.cpu).toBe(true);

  // Rapid edits while the first write is still waiting must queue cleanly on the next loop pass.
  void store.toggleAlert("disk");
  void store.setLanguage("en");
  void store.toggleMenuBarMetric("cpu");
  expect(writes).toHaveLength(1);

  firstWrite.resolve(writes[0]!);
  await pending;

  expect(writes).toHaveLength(2);
  expect(writes[1]!.alerts).toMatchObject({ cpu: true, disk: true });
  expect(writes[1]!.language).toBe("en");
  expect(writes[1]!.menuBarItems).toEqual(["disk", "cpu"]);
  expect(store.get().preferencesBusy).toBe(false);
  expect(store.get().preferences).toEqual(writes[1]);
});

test("failed writes roll back only submitted fields while preserving newer concurrent edits", async () => {
  const saved = basePreferences();
  const firstWrite = deferred<Preferences>();
  const writes: Preferences[] = [];
  const store = createPreferencesStore(makePort({
    loadPreferences: async () => saved,
    savePreferences: next => {
      writes.push(structuredClone(next));
      if (writes.length === 1) return firstWrite.promise;
      return Promise.resolve(next);
    },
  }));

  await store.load();
  const first = store.toggleAlert("cpu");
  // While the cpu toggle write is in flight, toggle disk and change language.
  void store.toggleAlert("disk");
  void store.setLanguage("en");

  firstWrite.reject(new Error("disk busy"));
  await first;

  // First failed write reverted cpu, then the loop saved the surviving concurrent edits (disk + language).
  expect(writes).toHaveLength(2);
  expect(writes[1]!.alerts.cpu).toBe(false);
  expect(writes[1]!.alerts.disk).toBe(true);
  expect(writes[1]!.language).toBe("en");
  expect(store.get().preferences?.alerts.cpu).toBe(false);
  expect(store.get().preferences?.alerts.disk).toBe(true);
  expect(store.get().preferences?.language).toBe("en");
});

test("charge management failure formats dedicated error and notifies charge hook", async () => {
  const saved = basePreferences({ chargeManagement: false });
  const events: Array<{ managementChanged: boolean; thresholdChanged: boolean; failed: boolean }> = [];
  const store = createPreferencesStore(makePort({
    loadPreferences: async () => saved,
    savePreferences: async () => { throw new Error("helper offline"); },
  }));
  store.configureHooks({ onChargePreferenceChange: e => events.push(e) });

  await store.load();
  await store.toggleChargeManagement(false);

  expect(store.get().draft.chargeManagement).toBe(false);
  expect(store.get().preferencesError).toContain("helper offline");
  expect(events).toEqual([{ managementChanged: true, thresholdChanged: false, failed: true }]);
});

test("stale alert, startup, launcher and tray preview responses cannot overwrite newer state", async () => {
  const firstAlert = deferred<string>();
  const firstStartup = deferred<StartupSettings>();
  const firstLauncher = deferred<LauncherSettings>();
  const firstPreview = deferred<MenuBarPreview>();
  let previewCalls = 0;

  const store = createPreferencesStore(makePort({
    alertError: () => firstAlert.promise,
    startupSettings: () => firstStartup.promise,
    launcherSettings: () => firstLauncher.promise,
    menuBarPreview: () => (++previewCalls === 1 ? firstPreview.promise : Promise.resolve({ text: "new", image: "" })),
  }));

  const pAlert = store.loadAlertError();
  store.setAlertError("denied");
  firstAlert.resolve("");
  await pAlert;
  expect(store.get().alertError).toBe("denied");

  const pPreview1 = store.refreshTrayPreview();
  const pPreview2 = store.refreshTrayPreview();
  await pPreview2;
  expect(store.get().trayPreview?.text).toBe("new");
  firstPreview.resolve({ text: "stale", image: "" });
  await pPreview1;
  expect(store.get().trayPreview?.text).toBe("new");

  const pStartup = store.loadStartup();
  const pLauncher = store.loadLauncher();
  // Resolve after newer requests or mutations.
  firstStartup.resolve({ enabled: false, available: true, error: "" });
  firstLauncher.resolve({
    enabled: false, files: false, weChat: false, shortcut: "Alt+Space",
    appearance: { theme: "frost", width: "normal", fontSize: "normal", radius: "normal", separation: "normal" },
    spotlightConflict: false, indexing: false, fileCount: 0, error: "",
  });
  await Promise.all([pStartup, pLauncher]);
  expect(store.get().startup?.enabled).toBe(false);
  expect(store.get().launcher?.enabled).toBe(false);
});

test("settings battery power-reading reactivity triggers on availability transitions without noisy re-renders", () => {
  const unavailable = { present: true, error: "", watts: null } as unknown as NonNullable<Parameters<typeof hasBatteryPowerReading>[0]>;
  const reading12 = { present: true, error: "", watts: 12 } as unknown as NonNullable<Parameters<typeof hasBatteryPowerReading>[0]>;
  const reading15 = { present: true, error: "", watts: 15.4 } as unknown as NonNullable<Parameters<typeof hasBatteryPowerReading>[0]>;
  const errored = { present: true, error: "sensor unavailable", watts: 12 } as unknown as NonNullable<Parameters<typeof hasBatteryPowerReading>[0]>;
  const absent = { present: false, error: "", watts: null } as unknown as NonNullable<Parameters<typeof hasBatteryPowerReading>[0]>;

  expect(hasBatteryPowerReading(unavailable)).toBe(false);
  expect(hasBatteryPowerReading(reading12)).toBe(true);
  expect(hasBatteryPowerReading(errored)).toBe(false);
  expect(hasBatteryPowerReading(absent)).toBe(false);

  // R7 P2-09: watts becoming available or unavailable MUST trigger Settings prop refresh
  // even while battery.present remains true.
  expect(settingsBatteryAvailabilityChanged(unavailable, reading12)).toBe(true);
  expect(settingsBatteryAvailabilityChanged(reading12, unavailable)).toBe(true);
  expect(settingsBatteryAvailabilityChanged(reading12, errored)).toBe(true);
  expect(settingsBatteryAvailabilityChanged(errored, reading12)).toBe(true);
  expect(settingsBatteryAvailabilityChanged(absent, unavailable)).toBe(true);

  // Steady-state watt fluctuations MUST NOT force full Settings re-renders.
  expect(settingsBatteryAvailabilityChanged(reading12, reading15)).toBe(false);
  expect(settingsBatteryAvailabilityChanged(unavailable, unavailable)).toBe(false);
});

test("R8-P2-05: Settings battery power availability stays synced across async history IPC, navigation, and visibility transitions", async () => {
  const makeSnapshot = (sequence: number, watts: number | null): Snapshot => ({
    sequence,
    historyGeneration: 1,
    updatedAt: "2026-12-26T00:00:00Z",
    disk: { capacityError: "", volume: { available: 100, total: 200 } },
    battery: { present: true, error: "", watts },
  } as unknown as Snapshot);

  async function runScenario(opts: {
    startWatts: number | null;
    nextWatts: number | null;
    mode: "regular" | "navigate-during-history" | "hide-during-history";
  }) {
    let page: Page = opts.mode === "navigate-during-history" ? "overview" : "settings";
    let snapshot: Snapshot | null = makeSnapshot(1, opts.startWatts);
    let history: Trend[] = [{ at: "2026-12-26T00:00:01Z" } as Trend];
    let hidden = false;
    let fullRenders = 0;
    let lastRenderedPowerAvailable: boolean | null = null;
    let releaseHistory: (() => void) | null = null;

    const coordinator = createSnapshotCoordinator({
      getPage: () => page,
      getSnapshot: () => snapshot,
      setSnapshot: s => { snapshot = s; },
      getHistory: () => history,
      setHistory: h => { history = h; },
      clearProcessHistory: () => {},
      getHistorySeconds: () => 60,
      isPaused: () => false,
      isStopped: () => false,
      isHidden: () => hidden,
      fetchHistory: async () => [],
      fetchHistorySince: () => new Promise<Trend[]>(resolve => {
        releaseHistory = () => resolve([{ at: "2026-12-26T00:00:02Z" } as Trend]);
      }),
      onClearDataError: () => {},
      onRenderFull: () => {
        fullRenders++;
        if (page === "settings") {
          lastRenderedPowerAvailable = hasBatteryPowerReading(snapshot?.battery);
          coordinator.markRendered(page, snapshot?.battery, true);
        } else {
          coordinator.markRendered(page, snapshot?.battery, false);
        }
      },
      onRenderLight: () => {},
      onAfterSnapshot: () => {},
      onHistoryError: () => {},
    });

    // Initial render on start page.
    if (page === "settings") {
      lastRenderedPowerAvailable = hasBatteryPowerReading(snapshot.battery);
      coordinator.markRendered("settings", snapshot.battery, true);
    }

    // Sequence jump (1 -> 3) forces async fetchHistorySince IPC.
    const receivePromise = coordinator.receive(makeSnapshot(3, opts.nextWatts));
    expect(releaseHistory).not.toBeNull();

    if (opts.mode === "navigate-during-history") {
      // User navigates to Settings while readHistory() is still awaiting IPC -> renders stale snapshot!
      page = "settings";
      lastRenderedPowerAvailable = hasBatteryPowerReading(snapshot.battery);
      coordinator.markRendered("settings", snapshot.battery, true);
      releaseHistory!();
      await receivePromise;
    } else if (opts.mode === "hide-during-history") {
      // Window hides while readHistory() is in flight; readHistory updates state.snapshot, then skips render while hidden.
      hidden = true;
      releaseHistory!();
      await receivePromise;
      // Later window becomes visible again -> flushIfReady MUST re-render Settings with the updated power availability!
      hidden = false;
      coordinator.flushIfReady();
      await Promise.resolve();
      await Promise.resolve();
    } else {
      releaseHistory!();
      await receivePromise;
    }

    // Steady-state next sample with same availability must NOT trigger extra full renders!
    const rendersAfterSync = fullRenders;
    const steadyWatts = opts.nextWatts == null ? null : opts.nextWatts + 2;
    await coordinator.receive({
      ...makeSnapshot(4, steadyWatts),
      latestTrend: { at: "2026-12-26T00:00:03Z" } as Trend,
    });
    return { lastRenderedPowerAvailable, extraSteadyRenders: fullRenders - rendersAfterSync };
  }

  for (const mode of ["regular", "navigate-during-history", "hide-during-history"] as const) {
    const gained = await runScenario({ startWatts: null, nextWatts: 12, mode });
    expect(gained.lastRenderedPowerAvailable).toBe(true);
    expect(gained.extraSteadyRenders).toBe(0);

    const lost = await runScenario({ startWatts: 12, nextWatts: null, mode });
    expect(lost.lastRenderedPowerAvailable).toBe(false);
    expect(lost.extraSteadyRenders).toBe(0);
  }
});

test("N-P2-01: snapshot coordinator re-renders Cleanup when disk capacity changes across navigation or hidden->visible transitions", async () => {
  const makeDiskSnapshot = (seq: number, available: number, total: number, capacityError = ""): Snapshot => ({
    sequence: seq,
    collectedAt: `2026-12-26T00:00:0${seq}Z`,
    battery: { present: false, powerWatts: null, powerSource: "" },
    disk: { capacityError, volume: { available, total } },
  } as unknown as Snapshot);

  async function runCleanupScenario(opts: {
    mode: "regular" | "navigate-during-history" | "hide-during-history";
    nextAvailable: number;
    nextCapacityError?: string;
  }) {
    let page: "overview" | "cleanup" = opts.mode === "navigate-during-history" ? "overview" : "cleanup";
    let snapshot: Snapshot = makeDiskSnapshot(1, 50_000, 500_000, "");
    let history: Trend[] = [{ at: "2026-12-26T00:00:01Z" } as Trend];
    let hidden = false;
    let fullRenders = 0;
    let lastRenderedAvailable: number | null = null;
    let lastRenderedError = "";
    let releaseHistory: (() => void) | null = null;

    const coordinator = createSnapshotCoordinator({
      getPage: () => page,
      getSnapshot: () => snapshot,
      setSnapshot: s => { snapshot = s; },
      getHistory: () => history,
      setHistory: h => { history = h; },
      clearProcessHistory: () => {},
      getHistorySeconds: () => 60,
      isPaused: () => false,
      isStopped: () => false,
      isHidden: () => hidden,
      fetchHistory: async () => [],
      fetchHistorySince: () => new Promise<Trend[]>(resolve => {
        releaseHistory = () => resolve([{ at: "2026-12-26T00:00:02Z" } as Trend]);
      }),
      onClearDataError: () => {},
      onRenderFull: () => {
        fullRenders++;
        if (page === "cleanup") {
          lastRenderedAvailable = snapshot.disk.volume.available;
          lastRenderedError = snapshot.disk.capacityError;
          coordinator.markRendered(page, snapshot.battery, true, snapshot.disk);
        } else {
          coordinator.markRendered(page, snapshot.battery, false, snapshot.disk);
        }
      },
      onRenderLight: () => {},
      onAfterSnapshot: () => {},
      onHistoryError: () => {},
    });

    if (page === "cleanup") {
      lastRenderedAvailable = snapshot.disk.volume.available;
      lastRenderedError = snapshot.disk.capacityError;
      coordinator.markRendered("cleanup", snapshot.battery, true, snapshot.disk);
    }

    const receivePromise = coordinator.receive(makeDiskSnapshot(3, opts.nextAvailable, 500_000, opts.nextCapacityError ?? ""));
    expect(releaseHistory).not.toBeNull();

    if (opts.mode === "navigate-during-history") {
      page = "cleanup";
      lastRenderedAvailable = snapshot.disk.volume.available;
      lastRenderedError = snapshot.disk.capacityError;
      coordinator.markRendered("cleanup", snapshot.battery, true, snapshot.disk);
      releaseHistory!();
      await receivePromise;
    } else if (opts.mode === "hide-during-history") {
      hidden = true;
      releaseHistory!();
      await receivePromise;
      hidden = false;
      coordinator.flushIfReady();
      await Promise.resolve();
      await Promise.resolve();
    } else {
      releaseHistory!();
      await receivePromise;
    }

    const rendersAfterSync = fullRenders;
    await coordinator.receive({
      ...makeDiskSnapshot(4, opts.nextAvailable, 500_000, opts.nextCapacityError ?? ""),
      latestTrend: { at: "2026-12-26T00:00:03Z" } as Trend,
    });
    return { lastRenderedAvailable, lastRenderedError, extraSteadyRenders: fullRenders - rendersAfterSync };
  }

  for (const mode of ["regular", "navigate-during-history", "hide-during-history"] as const) {
    const capacityChanged = await runCleanupScenario({ mode, nextAvailable: 64_000 });
    expect(capacityChanged.lastRenderedAvailable).toBe(64_000);
    expect(capacityChanged.extraSteadyRenders).toBe(0);

    const errChanged = await runCleanupScenario({ mode, nextAvailable: 50_000, nextCapacityError: "disk offline" });
    expect(errChanged.lastRenderedError).toBe("disk offline");
    expect(errChanged.extraSteadyRenders).toBe(0);
  }
});
