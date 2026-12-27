import { expect, test } from "bun:test";
import type { Snapshot, Trend } from "../src/mygo";
import { createSnapshotCoordinator } from "../src/snapshot-sync";
import type { Page } from "../src/views";

function sample(sequence: number) {
  const updatedAt = new Date(sequence * 1000).toISOString();
  return { sequence, historyGeneration: 1, updatedAt, latestTrend: { at: updatedAt } } as Snapshot;
}

function fixture() {
  const state = { snapshot: sample(1), history: [] as Trend[], paused: false, page: "overview" as Page };
  const history = Promise.withResolvers<Trend[]>();
  const renders: string[] = [];
  const coordinator = createSnapshotCoordinator({
    getSnapshot: () => state.snapshot,
    setSnapshot: next => { state.snapshot = next; },
    getHistory: () => state.history,
    setHistory: rows => { state.history = rows; },
    getHistorySeconds: () => 60,
    getPage: () => state.page,
    isPaused: () => state.paused,
    isHidden: () => false,
    isStopped: () => false,
    fetchHistory: () => history.promise,
    fetchHistorySince: () => history.promise,
    clearProcessHistory() {},
    onClearDataError() {},
    onAfterSnapshot() {},
    onHistoryError(reason) { throw reason; },
    onRenderFull() { renders.push(state.page); },
    onRenderLight() { renders.push("sidebar"); },
  });
  return { state, history, renders, coordinator };
}

test("a refresh started before pause queues its contiguous sample until resume", async () => {
  const { state, coordinator } = fixture();
  state.paused = true;
  await coordinator.readHistory(sample(2), true);
  expect(state.snapshot.sequence).toBe(1);
  expect(state.history).toEqual([]);
  state.paused = false;
  coordinator.flushIfReady();
  await Promise.resolve();
  expect(state.snapshot.sequence).toBe(2);
  expect(state.history).toEqual([sample(2).latestTrend]);
});

test("an explicit refresh while paused still updates the frozen view once", async () => {
  const { state, coordinator } = fixture();
  state.paused = true;
  await coordinator.readHistory(sample(2), false);
  expect(state.snapshot.sequence).toBe(2);
  expect(state.paused).toBe(true);
});

test("delayed history updates the active metric page but only the sidebar on unrelated forms", async () => {
  for (const page of ["cpu", "calculator"] as const) {
    const { state, coordinator, history, renders } = fixture();
    const update = coordinator.receive(sample(3));
    state.page = page;
    history.resolve([sample(3).latestTrend!]);
    await update;
    expect(state.snapshot.sequence).toBe(3);
    expect(renders).toEqual([page === "cpu" ? "cpu" : "sidebar"]);
  }
});
