// Live metric pages contain generated markup only. Retain their DOM nodes so
// updates do not restart images, replace charts or discard keyboard focus.
// Forms and React-owned pages keep their own update paths.
export function updateLiveContent(root: HTMLElement, html: string): void {
  const template = document.createElement("template");
  template.innerHTML = html;
  patchChildren(root, template.content);
}

function key(node: Node): string | null {
  return node instanceof Element ? node.getAttribute("data-row-key") : null;
}

function patchChildren(current: Node, next: Node): void {
  if (current.nodeName === "TBODY" && next.firstChild && key(next.firstChild)) {
    patchRows(current, next);
    return;
  }
  let keyed: Map<string, Node> | null = null;
  for (let existing = current.firstChild; existing; existing = existing.nextSibling) {
    const id = key(existing);
    if (id) {
      if (!keyed) keyed = new Map<string, Node>();
      keyed.set(id, existing);
    }
  }
  let cursor = current.firstChild;
  let child = next.firstChild;
  while (child) {
    const following = child.nextSibling;
    const id = key(child);
    const existing = id ? keyed?.get(id) ?? null : cursor;
    if (!existing || id !== key(existing)) {
      current.insertBefore(child, cursor);
      child = following;
      continue;
    }
    if (existing !== cursor) current.insertBefore(existing, cursor);
    cursor = existing.nextSibling;
    patchNode(existing, child);
    child = following;
  }
  while (cursor) { const unused = cursor; cursor = cursor.nextSibling; current.removeChild(unused); }
}

function patchNode(current: Node, next: Node): void {
  if (current === next) return;
  if (current.nodeType !== next.nodeType || current.nodeName !== next.nodeName) {
    current.parentNode!.replaceChild(next, current);
    return;
  }
  if (current instanceof Element && next instanceof Element) {
    const isDetails = current.tagName === "DETAILS";
    const curAttrs = current.attributes;
    for (let i = curAttrs.length - 1; i >= 0; i--) {
      const name = curAttrs[i]!.name;
      // Disclosure state belongs to the reader, not the incoming sample.
      if (isDetails && name === "open") continue;
      if (!next.hasAttribute(name)) current.removeAttribute(name);
    }
    const nextAttrs = next.attributes;
    for (let i = 0; i < nextAttrs.length; i++) {
      const attribute = nextAttrs[i]!;
      if (isDetails && attribute.name === "open") continue;
      if (current.getAttribute(attribute.name) !== attribute.value) current.setAttribute(attribute.name, attribute.value);
    }
    if (current.childNodes.length === 1 && next.childNodes.length === 1 && current.firstChild!.nodeType === 3 && next.firstChild!.nodeType === 3) {
      if (current.firstChild!.nodeValue !== next.firstChild!.nodeValue) current.firstChild!.nodeValue = next.firstChild!.nodeValue;
      return;
    }
    patchChildren(current, next);
  } else if (current.nodeValue !== next.nodeValue) {
    current.nodeValue = next.nodeValue;
  }
}

// CPU sorting often rotates groups of rows. Keep the longest ordered sequence
// in place instead of detaching almost the entire table on each sample.
function patchRows(current: Node, next: Node): void {
  const old = Array.from(current.childNodes);
  const rows = Array.from(next.childNodes);
  const byKey = new Map<string | null, { node: Node; index: number }>();
  for (let i = 0; i < old.length; i++) byKey.set(key(old[i]!), { node: old[i]!, index: i });
  const rowKeys = new Array<string | null>(rows.length);
  const positions = new Array<number>(rows.length);
  const incoming = new Set<string | null>();
  for (let i = 0; i < rows.length; i++) {
    const k = key(rows[i]!);
    rowKeys[i] = k;
    incoming.add(k);
    positions[i] = byKey.get(k)?.index ?? -1;
  }
  const tails: number[] = [], previous: number[] = [];
  for (let i = 0; i < positions.length; i++) {
    if (positions[i]! < 0) continue;
    let low = 0, high = tails.length;
    while (low < high) {
      const middle = (low + high) >>> 1;
      if (positions[tails[middle]!]! < positions[i]!) low = middle + 1; else high = middle;
    }
    previous[i] = low ? tails[low - 1]! : -1;
    tails[low] = i;
  }
  const retained = new Set<number>();
  for (let i = tails.at(-1) ?? -1; i >= 0; i = previous[i]!) retained.add(i);
  for (let i = 0; i < old.length; i++) {
    const node = old[i]!;
    if (!incoming.has(key(node))) current.removeChild(node);
  }
  let anchor: Node | null = null;
  for (let i = rows.length - 1; i >= 0; i--) {
    const nextRow = rows[i]!;
    const row = byKey.get(rowKeys[i]!)?.node ?? nextRow;
    if (!retained.has(i)) current.insertBefore(row, anchor);
    if (row !== nextRow) patchNode(row, nextRow);
    anchor = row;
  }
}
