import { mergeHistory } from "./history";
import type { Snapshot, Trend } from "./mygo";
import { hasBatteryPowerReading, metricPages, type Page } from "./views";

export interface SettingsBatterySignature {
  present: boolean;
  powerAvailable: boolean;
}

export interface CleanupDiskSignature {
  available: number | null;
  total: number | null;
  capacityError: string;
}

export function settingsBatterySignature(battery?: Snapshot["battery"] | null): SettingsBatterySignature {
  return {
    present: !!battery?.present,
    powerAvailable: hasBatteryPowerReading(battery),
  };
}

export function needsSettingsBatteryRender(
  rendered: SettingsBatterySignature | null,
  battery?: Snapshot["battery"] | null,
): boolean {
  const next = settingsBatterySignature(battery);
  return rendered === null || rendered.present !== next.present || rendered.powerAvailable !== next.powerAvailable;
}

export function cleanupDiskSignature(disk?: Snapshot["disk"] | null): CleanupDiskSignature {
  return {
    available: disk?.volume?.available ?? null,
    total: disk?.volume?.total ?? null,
    capacityError: disk?.capacityError ?? "",
  };
}

export function needsCleanupDiskRender(
  rendered: CleanupDiskSignature | null,
  disk?: Snapshot["disk"] | null,
): boolean {
  const next = cleanupDiskSignature(disk);
  return (
    rendered === null
    || rendered.available !== next.available
    || rendered.total !== next.total
    || rendered.capacityError !== next.capacityError
  );
}

export interface SnapshotCoordinatorDeps {
  getPage: () => Page;
  getSnapshot: () => Snapshot | null;
  setSnapshot: (snapshot: Snapshot) => void;
  getHistory: () => Trend[];
  setHistory: (history: Trend[]) => void;
  clearProcessHistory: () => void;
  getHistorySeconds: () => number | null;
  isPaused: () => boolean;
  isStopped: () => boolean;
  isHidden: () => boolean;
  fetchHistory: () => Promise<Trend[]>;
  fetchHistorySince: (at: string) => Promise<Trend[]>;
  onClearDataError: () => void;
  onRenderFull: () => void;
  onRenderLight: (snapshot: Snapshot) => void;
  onAfterSnapshot: (info: { hadBattery: boolean }) => void;
  onHistoryError: (reason: unknown) => void;
}

export function createSnapshotCoordinator(deps: SnapshotCoordinatorDeps) {
  let updating = false;
  let queuedSnapshot: Snapshot | null = null;
  let renderedSettingsBattery: SettingsBatterySignature | null = null;
  let renderedCleanupDisk: CleanupDiskSignature | null = null;

  function queueSnapshot(snapshot: Snapshot) {
    if (!queuedSnapshot || snapshot.sequence >= queuedSnapshot.sequence) queuedSnapshot = snapshot;
  }

  function markRendered(
    page: Page,
    battery: Snapshot["battery"] | null | undefined,
    reactReady: boolean,
    disk?: Snapshot["disk"] | null | undefined,
  ) {
    renderedSettingsBattery = page === "settings" && reactReady ? settingsBatterySignature(battery) : null;
    renderedCleanupDisk = page === "cleanup" && reactReady ? cleanupDiskSignature(disk) : null;
  }

  async function readHistory(snapshot: Snapshot, live: boolean) {
    const historySeconds = deps.getHistorySeconds();
    if (historySeconds == null) return;
    const current = deps.getSnapshot();
    const sameGeneration = current?.historyGeneration === snapshot.historyGeneration;
    let incoming: Trend[];
    if (sameGeneration && current && snapshot.sequence === current.sequence + 1 && snapshot.latestTrend) {
      incoming = [snapshot.latestTrend];
    } else if (sameGeneration && current && snapshot.sequence === current.sequence) {
      incoming = [];
    } else {
      const last = sameGeneration ? deps.getHistory().at(-1) : undefined;
      incoming = last ? await deps.fetchHistorySince(last.at) : await deps.fetchHistory();
    }
    if (live && deps.isPaused()) return queueSnapshot(snapshot);
    const latest = deps.getSnapshot();
    if (!latest || snapshot.sequence >= latest.sequence) {
      if (!sameGeneration) {
        deps.setHistory([]);
        deps.clearProcessHistory();
      }
      deps.setSnapshot(snapshot);
      if (incoming.length > 0 || !sameGeneration) {
        deps.setHistory(mergeHistory(deps.getHistory(), incoming, Date.parse(snapshot.updatedAt), historySeconds));
      }
    }
  }

  async function receive(snapshot: Snapshot) {
    if (deps.isStopped() || deps.getHistorySeconds() == null) return;
    const existing = deps.getSnapshot();
    if (existing && snapshot.sequence < existing.sequence) return;
    if (updating || deps.isPaused() || deps.isHidden()) {
      return queueSnapshot(snapshot);
    }
    updating = true;
    queuedSnapshot = null;
    const hadSnapshot = !!existing;
    const hadBattery = !!existing?.battery?.present;
    try {
      await readHistory(snapshot, true);
      if (deps.isPaused() || deps.isStopped()) return;
      if (deps.isHidden()) return queueSnapshot(snapshot);
      deps.onClearDataError();
      const page = deps.getPage();
      const latest = deps.getSnapshot() ?? snapshot;
      const settingsBatteryStale = page === "settings" && needsSettingsBatteryRender(renderedSettingsBattery, latest.battery);
      const cleanupDiskStale = page === "cleanup" && needsCleanupDiskRender(renderedCleanupDisk, latest.disk);
      // The visible page may have changed while history was loading.
      if (!hadSnapshot || metricPages.includes(page) || page === "about" || cleanupDiskStale || settingsBatteryStale) {
        deps.onRenderFull();
      } else {
        deps.onRenderLight(latest);
      }
      deps.onAfterSnapshot({ hadBattery });
    } catch (reason) {
      if (deps.isPaused() || deps.isStopped()) return;
      deps.onHistoryError(reason);
    } finally {
      updating = false;
      if (queuedSnapshot && !deps.isPaused() && !deps.isHidden() && !deps.isStopped()) {
        void receive(queuedSnapshot);
      }
    }
  }

  function flushIfReady() {
    if (deps.isPaused() || deps.isHidden() || deps.isStopped()) return;
    if (queuedSnapshot) {
      const pending = queuedSnapshot;
      queuedSnapshot = null;
      void receive(pending);
      return;
    }
    const page = deps.getPage();
    if (page === "settings" && needsSettingsBatteryRender(renderedSettingsBattery, deps.getSnapshot()?.battery)) {
      deps.onRenderFull();
      return;
    }
    if (page === "cleanup" && needsCleanupDiskRender(renderedCleanupDisk, deps.getSnapshot()?.disk)) {
      deps.onRenderFull();
    }
  }

  function getRenderedSettingsBattery() {
    return renderedSettingsBattery;
  }

  function getRenderedCleanupDisk() {
    return renderedCleanupDisk;
  }

  return {
    readHistory,
    receive,
    queueSnapshot,
    markRendered,
    flushIfReady,
    getRenderedSettingsBattery,
    getRenderedCleanupDisk,
  };
}
