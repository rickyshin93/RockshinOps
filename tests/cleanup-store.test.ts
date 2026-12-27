import { afterAll, beforeAll, expect, test } from "bun:test";
import { cleanupStore, revealCleanup, scanCleanup, stopCleanup } from "../src/cleanup-store";
import type { CleanupScan } from "../src/mygo";

const previous = { mygo: (globalThis as any).mygo, setInterval: globalThis.setInterval };
const scan = (id: number): CleanupScan => ({ id, categories: [], idleDays: 7 });
let pending = Promise.withResolvers<CleanupScan>();
let reveal = Promise.withResolvers<void>();
let cancel = Promise.withResolvers<void>();
let progress: () => Promise<void>;
let completed = 0;
let failed = false;
let cancels = 0;

beforeAll(() => {
  (globalThis as any).mygo = { callWith: async (method: string) => {
    switch (method) {
      case "Storage.ScanCleanup": return pending.promise;
      case "Storage.CleanupProgress":
        if (failed) throw Error("poll failed");
        return { category: "Cache", completed, total: 3 };
      case "Storage.CancelCleanupScan": cancels++; return cancel.promise;
      case "Storage.RevealCleanupItem": return reveal.promise;
      default: throw Error(method);
    }
  } };
  globalThis.setInterval = ((fn: () => Promise<void>) => { progress = fn; return 0; }) as unknown as typeof setInterval;
});
afterAll(() => {
  (globalThis as any).mygo = previous.mygo;
  globalThis.setInterval = previous.setInterval;
});

test("a failed first progress read cannot block cancelling a quick scan", async () => {
  pending = Promise.withResolvers<CleanupScan>();
  failed = true;
  const active = scanCleanup();
  await progress();
  const interrupted = cleanupStore.get();
  cancel.resolve();
  await stopCleanup();
  pending.reject(Error("scan cancelled"));
  await active;
  expect(interrupted.progressFailed).toBe(true);
  expect(interrupted.progress).toBeNull();
  expect(cancels).toBe(1);
  expect(cleanupStore.get().cancelled).toBe(true);
  expect(cleanupStore.get().error).toBe("");
});

test("progress recovers after an error and tracks repeated category names", async () => {
  pending = Promise.withResolvers<CleanupScan>();
  const active = scanCleanup();
  failed = true;
  await progress();
  failed = false;
  completed = 0;
  await progress();
  completed = 1;
  await progress();
  const current = cleanupStore.get();
  pending.resolve(scan(2));
  await active;
  expect(current.error).toBe("");
  expect(current.progressFailed).toBe(false);
  expect(current.progress?.completed).toBe(1);
});

test("a delayed reveal error cannot overwrite a new cleanup review", async () => {
  pending = Promise.withResolvers<CleanupScan>();
  pending.resolve(scan(3));
  await scanCleanup();
  reveal = Promise.withResolvers<void>();
  const showing = revealCleanup("/fixture");
  pending = Promise.withResolvers<CleanupScan>();
  pending.resolve(scan(4));
  await scanCleanup();
  reveal.reject(Error("old review"));
  await showing;
  expect(cleanupStore.get().error).toBe("");
});

test("a late cancellation error cannot replace a scan that already finished", async () => {
  pending = Promise.withResolvers<CleanupScan>();
  cancel = Promise.withResolvers<void>();
  failed = false;
  const active = scanCleanup();
  await progress();
  const stopping = stopCleanup();
  pending.resolve(scan(5));
  await active;
  cancel.reject(Error("stale stop"));
  await stopping;
  expect(cleanupStore.get().error).toBe("");
});
