import { expect, test } from "bun:test";
import { createMenuBarImageCache, currentMenuBarItem, menuBarImageKey, mergeMenuBarImages, moveMenuBarItem, pruneMenuBarImages, reconcileMenuBarState, recordMenuBarImage, trailingFixedIndex } from "../src/menu-bar-layout";
import type { Item } from "../src/mygo";

const item = (id: number, section: string, movable = true): Item => ({ id, pid: 42, section, name: String(id), owner: "test", image: "", x: id * 20, width: 20, movable });
test("capture events survive stale reads without undoing moves or crossing process identity", () => {
  const state = { supported: true, accessibility: true, screenRecording: true, capturing: true, expanded: false, panelVisible: false, iceRunning: false, barDark: false, error: "", items: [item(1, "hidden"), item(2, "visible")] };
  const images = createMenuBarImageCache();
  recordMenuBarImage(images, { id: 1, pid: 42, image: "captured" });
  const updated = mergeMenuBarImages(state, images);
  expect(updated.items[0]!.image).toBe("captured");
  expect(updated.items[0]!.section).toBe("hidden");
  expect(updated.items[1]).toBe(state.items[1]);
  expect(mergeMenuBarImages(updated, images)).toBe(updated);
  const moved = { ...state, items: [item(1, "visible"), { ...item(2, "hidden"), pid: 99 }] };
  recordMenuBarImage(images, { id: 2, pid: 42, image: "exited-process" });
  expect(mergeMenuBarImages(moved, images).items.map(i => [i.section, i.image])).toEqual([["visible", "captured"], ["hidden", ""]]);
});
test("moving an icon updates section and inserts before the target immediately", () => {
  const original = [item(1, "visible"), item(2, "visible"), item(3, "hidden"), item(4, "hidden")];
  const result = moveMenuBarItem(original, item(2, ""), "hidden", 4);
  expect(result.filter(i => i.section === "hidden").map(i => i.id)).toEqual([3, 2, 4]);
  expect(result.filter(i => i.section === "visible").map(i => i.id)).toEqual([1]);
  expect(original[1]!.section).toBe("visible");
});
test("dropping on a section appends, and reordering does not duplicate an item", () => {
  const original = [item(1, "visible"), item(2, "hidden"), item(3, "hidden")];
  expect(moveMenuBarItem(original, item(1, ""), "hidden").filter(i => i.section === "hidden").map(i => i.id)).toEqual([2, 3, 1]);
  expect(moveMenuBarItem(original, item(3, ""), "hidden", 2).filter(i => i.section === "hidden").map(i => i.id)).toEqual([3, 2]);
});
test("revealing an icon previews the native slot immediately beside the divider", () => {
  const original = [item(1, "visible"), item(2, "visible"), item(3, "hidden")];
  expect(moveMenuBarItem(original, item(3, ""), "visible").filter(i => i.section === "visible").map(i => i.id)).toEqual([3, 1, 2]);
});
test("a manual drop past the last visible icon keeps its end position", () => {
  const original = [item(1, "visible"), item(2, "visible"), item(3, "hidden")];
  expect(moveMenuBarItem(original, item(3, ""), "visible", 0, true).map(i => i.id)).toEqual([1, 2, 3]);
});

test("unchanged polling retains the rendered state, while visible changes are detected", async () => {
  const { sameMenuBarState } = await import("../src/menu-bar-layout");
  const original = { supported: true, accessibility: true, screenRecording: true, capturing: false, expanded: false, panelVisible: false, iceRunning: false, barDark: false, error: "", items: [item(1, "visible"), item(2, "hidden")] };
  expect(sameMenuBarState(original, structuredClone(original))).toBe(true);
  expect(sameMenuBarState(original, { ...original, agentLayout: true })).toBe(false);
  // Absolute native coordinates can change when the system bar expands; the UI uses order/section.
  expect(sameMenuBarState(original, { ...original, items: original.items.map(i => ({ ...i, x: i.x + 100 })) })).toBe(true);
  expect(sameMenuBarState(original, { ...original, items: [...original.items].reverse() })).toBe(false);
  for (const patch of [{ section: "visible" }, { own: true }, { toggle: true }, { image: "new image" }, { name: "new name" }, { movable: false }]) {
    expect(sameMenuBarState(original, { ...original, items: [original.items[0]!, { ...original.items[1]!, ...patch }] })).toBe(false);
  }
  expect(sameMenuBarState(original, { ...original, error: "Permission lost" })).toBe(false);
  expect(sameMenuBarState(original, { ...original, accessibility: false })).toBe(false);
  expect(reconcileMenuBarState(original, structuredClone(original))).toBe(original);
  const expanded = reconcileMenuBarState(original, { ...original, expanded: true, items: original.items.map(i => ({ ...i, x: i.x + 100 })) });
  expect(expanded.expanded).toBe(true);
  expect(expanded.items).toBe(original.items);
  const renamed = reconcileMenuBarState(original, { ...original, items: [{ ...original.items[0]!, name: "Renamed" }, original.items[1]!] });
  expect(renamed.items[0]!.name).toBe("Renamed");
  expect(renamed.items).not.toBe(original.items);
});

test("a vanished icon cannot be inserted into a section by a stale drag", () => {
  const current = [item(2, "visible")];
  expect(moveMenuBarItem(current, item(7, "hidden"), "visible")).toBe(current);
  expect(moveMenuBarItem(current, item(7, "hidden"), "hidden")).toBe(current);
});

test("selection and drags follow the current owner and section", () => {
  const selected = item(1, "hidden");
  const moved = item(1, "visible");
  expect(currentMenuBarItem([moved], selected)).toBe(moved);
  const restarted = [{ ...moved, pid: 89 }];
  expect(currentMenuBarItem(restarted, selected)).toBeUndefined();
  expect(moveMenuBarItem(restarted, selected, "hidden")).toBe(restarted);
});

test("fixed macOS system icons stay pinned at the right edge and cannot be moved", () => {
  const bento = item(10, "visible", false);
  const clock = item(11, "visible", false);
  const original = [item(1, "visible"), item(2, "visible"), bento, clock, item(3, "hidden")];
  expect(trailingFixedIndex(original.filter(i => i.section === "visible"))).toBe(2);
  expect(trailingFixedIndex([bento, clock])).toBe(0);
  expect(trailingFixedIndex([item(1, "visible"), item(2, "visible")])).toBe(2);

  expect(moveMenuBarItem(original, bento, "hidden")).toBe(original);
  expect(moveMenuBarItem(original, clock, "visible", 1)).toBe(original);

  expect(moveMenuBarItem(original, item(1, "visible"), "visible", 0, true).filter(i => i.section === "visible").map(i => i.id)).toEqual([2, 1, 10, 11]);
  expect(moveMenuBarItem(original, item(1, "visible"), "visible", clock.id).filter(i => i.section === "visible").map(i => i.id)).toEqual([2, 1, 10, 11]);
  expect(moveMenuBarItem(original, item(3, "hidden"), "visible", 0, true).filter(i => i.section === "visible").map(i => i.id)).toEqual([1, 2, 3, 10, 11]);

  const onlyFixed = [bento, clock, item(3, "hidden")];
  expect(moveMenuBarItem(onlyFixed, item(3, "hidden"), "visible", 0, true).filter(i => i.section === "visible").map(i => i.id)).toEqual([3, 10, 11]);
});

test("the expand arrow can move within Visible but cannot enter either hidden section", () => {
  const toggle = { ...item(4, "visible"), own: true, toggle: true };
  const disk = { ...item(1, "visible"), own: true };
  const items = [disk, toggle, item(2, "visible"), item(3, "visible", false), item(5, "hidden")];
  expect(moveMenuBarItem(items, toggle, "visible", disk.id).map(i => i.id)).toEqual([4, 1, 2, 3, 5]);
  expect(moveMenuBarItem(items, toggle, "visible", 0, true).map(i => i.id)).toEqual([1, 2, 4, 3, 5]);
  for (const section of ["hidden", "alwaysHidden"]) {
    expect(moveMenuBarItem(items, { id: 4, pid: 42 }, section, 0, true)).toBe(items);
    expect(moveMenuBarItem(items, disk, section).find(i => i.id === disk.id)?.section).toBe(section);
  }
});

test("versioned (id,pid) image cache preserves newer events across PID reuse and authoritative snapshots", () => {
  const cache = createMenuBarImageCache();
  // Step 1: Authoritative snapshot v3 has (id: 1, pid: 10).
  const snapV3 = {
    supported: true, accessibility: true, screenRecording: true, capturing: false,
    expanded: false, panelVisible: false, iceRunning: false, barDark: false, agentLayout: false,
    imageVersion: 3, error: "", items: [{ ...item(1, "hidden"), pid: 10, image: "v3-old-pid" }],
  };
  pruneMenuBarImages(cache, snapV3);

  // Step 2: Newer event v5 arrives for reused window ID with NEW PID 11 before snapshot v4 lands.
  expect(recordMenuBarImage(cache, { id: 1, pid: 11, image: "v5-new-pid", version: 5 })).toBe(true);

  // Step 3: Late older event v2 for old PID 10 MUST NOT overwrite PID 11's v5 entry (and is rejected by snapshotVersion 3).
  expect(recordMenuBarImage(cache, { id: 1, pid: 10, image: "v2-stale-pid", version: 2 })).toBe(false);
  expect(cache.entries.get(menuBarImageKey(1, 11))?.image).toBe("v5-new-pid");

  // Even if prune is called with v3 again, future v5 event for (1, 11) MUST survive!
  pruneMenuBarImages(cache, snapV3);
  expect(cache.entries.has(menuBarImageKey(1, 11))).toBe(true);

  // Step 4: Authoritative snapshot v4 arrives with (1, 11) empty image -> v5 event overlays cleanly!
  const snapV4 = { ...snapV3, imageVersion: 4, items: [{ ...item(1, "hidden"), pid: 11, image: "" }] };
  pruneMenuBarImages(cache, snapV4);
  const overlaidV4 = mergeMenuBarImages(snapV4, cache);
  expect(overlaidV4.items[0]!.image).toBe("v5-new-pid");

  // Out-of-order older event for same (1, 11) is rejected.
  expect(recordMenuBarImage(cache, { id: 1, pid: 11, image: "v4-older", version: 4 })).toBe(false);

  // Future event v8 for item (99, 42) MUST survive snapshot v7 (v8 > v7), while older v5 entry for (1, 11) is pruned by v7!
  expect(recordMenuBarImage(cache, { id: 99, pid: 42, image: "v8-future", version: 8 })).toBe(true);
  const snapV7 = {
    ...snapV3, barDark: true, imageVersion: 7,
    items: [{ ...item(1, "hidden"), pid: 11, image: "v7-dark" }],
  };
  expect(mergeMenuBarImages(snapV7, cache)).toBe(snapV7);
  pruneMenuBarImages(cache, snapV7);
  expect(cache.entries.has(menuBarImageKey(1, 11))).toBe(false);
  expect(cache.entries.has(menuBarImageKey(99, 42))).toBe(true);

  // An out-of-order stale snapshot v3 after v7 MUST NOT rewind snapshotVersion or prune v8!
  pruneMenuBarImages(cache, snapV3);
  expect(cache.snapshotVersion).toBe(7);
  expect(cache.entries.has(menuBarImageKey(99, 42))).toBe(true);

  // Authoritative snapshot v8 without (99, 42) proves item 99 is absent at v8 -> prunes it!
  const snapV8 = { ...snapV7, imageVersion: 8 };
  pruneMenuBarImages(cache, snapV8);
  expect(cache.entries.has(menuBarImageKey(99, 42))).toBe(false);

  // A newer capture event (v9 >= state.imageVersion 8) overlays cleanly.
  expect(recordMenuBarImage(cache, { id: 1, pid: 11, image: "v9-live", version: 9 })).toBe(true);
  const overlaidV8 = mergeMenuBarImages(snapV8, cache);
  expect(overlaidV8.items[0]!.image).toBe("v9-live");
});
