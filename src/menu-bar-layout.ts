import type { ImageUpdate, Item, State } from "./mygo";

// A capture event can arrive before an older configuration/poll response.
// Overlay received images only; never let it change layout or process identity.
export function mergeMenuBarImages(state: State, images: ReadonlyMap<number, ImageUpdate>): State {
  let changed = false;
  const items = state.items.map(item => {
    const image = images.get(item.id);
    if (!image || image.pid !== item.pid || image.image === item.image) return item;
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
    && Boolean(a.agentLayout) === Boolean(b.agentLayout) && a.error === b.error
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
