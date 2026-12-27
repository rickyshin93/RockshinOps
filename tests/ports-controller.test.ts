import { expect, test } from "bun:test";
import { createPortsController, type PortsPort } from "../src/ports-controller";
import type { ViewState } from "../src/views";

function makeState(): ViewState {
  return {
    page: "connections",
    info: null,
    snapshot: null,
    history: [],
    range: 60,
    paused: false,
    processes: {
      updatedAt: "2026-04-20T00:00:00Z",
      total: 1,
      error: "",
      items: [{ pid: 4321, name: "node", app: "Node", identity: "id-4321", cpu: 0, memory: 0, threads: 1, mine: true, user: "me", state: "running" }],
    },
    connections: {
      updatedAt: "2026-04-20T00:00:00Z",
      error: "",
      items: [{ protocol: "TCP", family: "IPv4", state: "LISTEN", local: "127.0.0.1:3000", remote: "*:*", pid: 4321, process: "node", processIdentity: "id-4321", user: "me", rttMs: null, download: null, upload: null, rxBytes: null, txBytes: null }],
    },
    connectionSort: null,
    connectionMode: "ports",
    portScope: "all",
    favoritePorts: [],
    portsLoaded: false,
    selectedProcess: null,
    query: "",
    sort: "cpu",
    onlyMine: false,
    busy: false,
    processError: "",
    connectionError: "",
    devices: null,
    deviceBusy: "",
    deviceError: "",
    deviceNetworks: null,
    deviceVolumeDraft: null,
  } as unknown as ViewState;
}

function makePort(overrides?: Partial<PortsPort>): PortsPort {
  return {
    favoritePorts: async () => [3000],
    saveFavoritePorts: async ports => ports,
    copyPortAddress: async () => {},
    terminatePortProcess: async () => {},
    refreshAfterTerminate: async () => {},
    ...overrides,
  };
}

test("favorites load and toggle guard against unloaded state and persist cleanly", async () => {
  const state = makeState();
  const saved: number[][] = [];
  const ctrl = createPortsController(makePort({
    favoritePorts: async () => [3000],
    saveFavoritePorts: async ports => { saved.push(ports); return ports; },
  }), { state, render() {}, confirm: () => true, inspectProcess: async () => {} });

  // Must ignore toggle before initial favorites load completes.
  await ctrl.toggleFavorite(8080);
  expect(saved).toHaveLength(0);

  await ctrl.loadFavorites();
  expect(state.portsLoaded).toBe(true);
  expect(state.favoritePorts).toEqual([3000]);

  await ctrl.toggleFavorite(8080);
  expect(saved).toEqual([[3000, 8080]]);
  expect(state.favoritePorts).toEqual([3000, 8080]);
});

test("re-entering Connections shares the pending favorites read and preserves subsequent edits", async () => {
  const state = makeState();
  const read = Promise.withResolvers<number[]>();
  let reads = 0;
  const ctrl = createPortsController(makePort({
    favoritePorts: () => { reads++; return read.promise; },
  }), { state, render() {}, confirm: () => true, inspectProcess: async () => {} });

  const first = ctrl.loadFavorites();
  const second = ctrl.loadFavorites();
  read.resolve([3000]);
  await Promise.all([first, second]);
  expect(reads).toBe(1);
  await ctrl.toggleFavorite(8080);
  expect(state.favoritePorts).toEqual([3000, 8080]);
});

test("switching connection modes keeps an outstanding quit exclusive and its refresh receipt intact", async () => {
  const state = makeState();
  const refresh = Promise.withResolvers<void>();
  const started = Promise.withResolvers<void>();
  let calls = 0;
  const ctrl = createPortsController(makePort({
    terminatePortProcess: async () => { calls++; },
    refreshAfterTerminate: () => { started.resolve(); return refresh.promise; },
  }), { state, render() {}, confirm: () => true, inspectProcess: async () => {} });

  const key = "3000:4321:id-4321";
  const first = ctrl.closePort(key);
  await started.promise;
  const receipt = state.portMessage?.text;
  expect(receipt).toContain("3000");
  for (const connectionMode of ["all", "ports"]) {
    ctrl.onClick!({ dataset: { connectionMode } } as HTMLButtonElement);
  }
  const second = ctrl.closePort(key);
  refresh.reject(new Error("timeout"));
  await Promise.all([first, second]);
  expect(calls).toBe(1);
  expect(state.portMessage?.text).toContain(receipt!);
  expect(state.portMessage?.text).toContain("timeout");
  expect(state.portAction).toBeUndefined();
});

test("closePort validates live identity, respects cancel, and keeps receipt if post-kill refresh fails", async () => {
  const state = makeState();
  let confirmed = false;
  const killed: Array<{ pid: number; identity: string; port: number }> = [];
  const ctrl = createPortsController(makePort({
    terminatePortProcess: async (pid, identity, port) => { killed.push({ pid, identity, port }); },
    refreshAfterTerminate: async () => { throw new Error("timeout"); },
  }), { state, render() {}, confirm: () => confirmed, inspectProcess: async () => {} });

  await ctrl.closePort("3000:4321:stale-id");
  expect(killed).toHaveLength(0);
  expect(state.portMessage?.error).toBe(true);

  await ctrl.closePort("3000:4321:id-4321");
  expect(killed).toHaveLength(0);

  confirmed = true;
  await ctrl.closePort("3000:4321:id-4321");
  expect(killed).toEqual([{ pid: 4321, identity: "id-4321", port: 3000 }]);
  expect(state.portMessage?.error).toBe(true);
  expect(state.portMessage?.text).toContain("timeout");
  expect(state.portAction).toBeUndefined();
});
