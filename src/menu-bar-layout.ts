import type { ImageUpdate, Item, State } from "./mygo";

export type MenuBarImageKey = `${number}:${number}`;

export interface MenuBarImageCache {
  entries: Map<MenuBarImageKey, ImageUpdate>;
  snapshotVersion: number;
}

export function menuBarImageKey(id: number, pid: number): MenuBarImageKey {
  return `${id}:${pid}`;
}

export function createMenuBarImageCache(): MenuBarImageCache {
  return { entries: new Map(), snapshotVersion: 0 };
}

// Store an incoming async capture event keyed by (id, pid) only when it is not older than
// the highest authoritative snapshot version or an existing entry for the same (id, pid).
export function recordMenuBarImage(cache: MenuBarImageCache, update: ImageUpdate): boolean {
  const version = update.version ?? 0;
  if (cache.snapshotVersion > 0 && version < cache.snapshotVersion) {
    return false;
  }
  const key = menuBarImageKey(update.id, update.pid);
  const existing = cache.entries.get(key);
  if (existing && version < (existing.version ?? 0)) {
    return false;
  }
  cache.entries.set(key, update);
  return true;
}

// Drop cached image events proven superseded or absent by an authoritative State snapshot.
// Never prune events strictly newer than the snapshot (version > state.imageVersion), and
// ignore out-of-order stale snapshots (state.imageVersion < cache.snapshotVersion).
export function pruneMenuBarImages(cache: MenuBarImageCache, state: State): void {
  const stateVersion = state.imageVersion ?? 0;
  if (stateVersion > 0 && stateVersion < cache.snapshotVersion) {
    return;
  }
  if (stateVersion > cache.snapshotVersion) {
    cache.snapshotVersion = stateVersion;
  }
  const live = new Set<MenuBarImageKey>();
  for (const item of state.items) live.add(menuBarImageKey(item.id, item.pid));
  for (const [key, entry] of cache.entries) {
    const entryVersion = entry.version ?? 0;
    if (stateVersion > 0) {
      if (entryVersion < stateVersion || (entryVersion === stateVersion && !live.has(key))) {
        cache.entries.delete(key);
      }
    } else if (entryVersion === 0 && !live.has(key)) {
      cache.entries.delete(key);
    }
  }
}

// A capture event can arrive before an older configuration/poll response.
// Overlay received images only when (id, pid) identity matches AND the event is not older than the snapshot.
export function mergeMenuBarImages(state: State, cache: MenuBarImageCache): State {
  let changed = false;
  const stateVersion = state.imageVersion ?? 0;
  const items = state.items.map(item => {
    const image = cache.entries.get(menuBarImageKey(item.id, item.pid));
    if (!image || image.image === item.image) return item;
    if (stateVersion > 0 && (image.version ?? 0) < stateVersion) return item;
    changed = true;
    return { ...item, image: image.image };
  });
  return changed ? { ...state, items } : state;
}

// Expansion moves native windows, but does not change their preview content.
export function reconcileMenuBarState(previous: State, next: State): State {
  if (sameMenuBarState(previous, next)) return previous;
  return sameMenuBarState({ ...next, items: previous.items }, next)
    ? { ...next, items: previous.items } : next;
}

// Native polling returns fresh objects even when nothing displayed has changed.
export function sameMenuBarState(a: State, b: State): boolean {
  return a.supported === b.supported && a.accessibility === b.accessibility
    && a.screenRecording === b.screenRecording && a.capturing === b.capturing
    && a.expanded === b.expanded && a.panelVisible === b.panelVisible
    && a.iceRunning === b.iceRunning && Boolean(a.barDark) === Boolean(b.barDark)
    && Boolean(a.agentLayout) === Boolean(b.agentLayout)
    && (a.imageVersion ?? 0) === (b.imageVersion ?? 0) && a.error === b.error
    && a.items.length === b.items.length && a.items.every((item, index) => {
      const next = b.items[index]!;
      return item.id === next.id && item.pid === next.pid && item.section === next.section
        && item.name === next.name && item.owner === next.owner && item.image === next.image
        && item.own === next.own && item.toggle === next.toggle && item.width === next.width && item.movable === next.movable;
    });
}

export type MenuBarIdentity = Pick<Item, "id" | "pid">;

export function currentMenuBarItem(items: Item[], identity: MenuBarIdentity | null) {
  return identity && items.find(item => item.id === identity.id && item.pid === identity.pid);
}

// macOS pins system items like Control Center and Clock to the right edge.
export function trailingFixedIndex(items: readonly Pick<Item, "movable">[]): number {
  let index = items.length;
  while (index > 0 && !items[index - 1]!.movable) index--;
  return index;
}

export function canMoveToSection(item: Item, section: string): boolean {
  return item.movable && (!item.toggle || section === "visible");
}

// Preview the exact move requested from macOS; the native result confirms it.
export function moveMenuBarItem(items: Item[], identity: MenuBarIdentity, section: string, before = 0, atEnd = false): Item[] {
  const original = currentMenuBarItem(items, identity);
  if (!original || !canMoveToSection(original, section)) return items;
  const moving = { ...original, section };
  const remaining = items.filter(item => item.id !== original.id);
  const sectionIndices: number[] = [];
  remaining.forEach((item, index) => { if (item.section === section) sectionIndices.push(index); });
  const fixedOffset = trailingFixedIndex(sectionIndices.map(index => remaining[index]!));
  const fixedStart = fixedOffset < sectionIndices.length
    ? sectionIndices[fixedOffset]!
    : (sectionIndices.length ? sectionIndices[sectionIndices.length - 1]! + 1 : remaining.length);
  let target = before ? remaining.findIndex(item => item.id === before)
    : !atEnd && section === "visible" && original.section !== section ? (sectionIndices[0] ?? -1) : -1;
  if (target > fixedStart) target = fixedStart;
  remaining.splice(target >= 0 ? target : fixedStart, 0, moving);
  return remaining;
}
