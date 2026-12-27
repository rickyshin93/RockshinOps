import { expect, test } from "bun:test";
import { createClipboardController, type ClipboardPort } from "../src/clipboard-controller";
import type { ClipboardViewState } from "../src/clipboard-view";
import type { LauncherSearch } from "../src/mygo";

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

function makeHistory(version: number, id = "item-1", imageOnly = false): LauncherSearch {
  return {
    query: "",
    items: [{
      id, kind: "clipboard", title: "Hello", subtitle: "Copy", detail: "", path: "",
      clipboardKind: imageOnly ? "image" : "text", clipboardImage: imageOnly, clipboardImageText: false,
      clipboardPinned: false, clipboardSource: "Notes", clipboardAt: "2026-04-20T00:00:00Z", clipboardLength: 5,
    }],
    clipboardSnippets: [],
    clipboardStatus: { available: true, paused: false, warning: "", accessibility: true },
    clipboardBytes: 128,
    clipboardLimit: 1024,
    pasteTarget: { app: "Notes", version },
  } as unknown as LauncherSearch;
}

function makeHarness(portOverrides?: Partial<ClipboardPort>) {
  const state: ClipboardViewState & { query: string } = { query: "" };
  let active = true;
  let hidden = false;
  let clearedBody = 0;
  let closedDialogs = 0;
  const pasted: Array<{ id: string; plain: boolean; version: number }> = [];
  const port: ClipboardPort = {
    history: async () => makeHistory(1),
    copy: async () => {},
    paste: async (id, plain, version) => { pasted.push({ id, plain, version }); },
    setPinned: async () => {},
    clear: async () => {},
    saveSnippet: async () => {},
    openAccessibility: async () => {},
    ...portOverrides,
  };
  let controller!: ReturnType<typeof createClipboardController>;
  controller = createClipboardController(port, {
    state,
    isActive: () => active,
    isHidden: () => hidden,
    render() { controller.markRendered(); },
    resetScroll() {},
    clearBody() { clearedBody++; },
    focusSearch() {},
    isCurrentEpoch: () => true,
    openSnippetDialog() {},
    openPreview() {},
    closeDialogs() { closedDialogs++; },
    scheduleCopyFeedbackReset: (cb, ms) => setTimeout(cb, ms),
    cancelCopyFeedbackReset: timer => { if (timer) clearTimeout(timer); },
    nextFrame: async () => {},
  });
  return {
    state,
    controller,
    pasted,
    setActive(v: boolean) { active = v; },
    setHidden(v: boolean) { hidden = v; },
    counts: () => ({ clearedBody, closedDialogs }),
  };
}

test("Enter pressed during an in-flight search waits for results and pastes the fresh top row", async () => {
  const searchDeferred = deferred<LauncherSearch>();
  const h = makeHarness({ history: () => searchDeferred.promise });

  h.state.query = "hel";
  h.controller.onSearch?.("hel");
  const enterPromise = h.controller.submitEnter({
    fromSearch: true,
    modifier: false,
    shift: false,
    isFocusStillOnTarget: () => true,
  });

  searchDeferred.resolve(makeHistory(7, "fresh-row"));
  await enterPromise;

  expect(h.pasted).toEqual([{ id: "fresh-row", plain: false, version: 7 }]);
});

test("paste rejects when displayed pasteTarget version diverges from live clipboard history", async () => {
  const h = makeHarness({ history: async () => makeHistory(1, "item-1") });
  await h.controller.load();
  // Mutate underlying history pasteTarget without marking a fresh render.
  h.state.clipboardHistory = makeHistory(2, "item-1");

  await h.controller.runAction("paste", "item-1");
  expect(h.pasted).toHaveLength(0);
  expect(h.state.clipboardError).toContain("目标应用已变化");
});

test("Shift+Enter on an image-only row reports unsupported instead of invoking plain paste", async () => {
  const h = makeHarness({ history: async () => makeHistory(3, "img-1", true) });
  await h.controller.load();

  await h.controller.submitEnter({
    fromSearch: false,
    targetId: "img-1",
    modifier: false,
    shift: true,
    isFocusStillOnTarget: () => true,
  });

  expect(h.pasted).toHaveLength(0);
  expect(h.state.clipboardError).toBe("只有文本可以去除格式。");
});

test("hiding the window clears clipboard state, closes dialogs and drops stale responses", async () => {
  const pending = deferred<LauncherSearch>();
  const h = makeHarness({ history: () => pending.promise });

  const loadPromise = h.controller.load();
  h.setHidden(true);
  h.controller.onVisibilityChange?.(true);
  pending.resolve(makeHistory(4));
  await loadPromise;

  expect(h.state.clipboardHistory).toBeNull();
  expect(h.counts()).toEqual({ clearedBody: 1, closedDialogs: 1 });
});
