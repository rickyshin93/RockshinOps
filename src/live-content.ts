let sharedTemplate: HTMLTemplateElement | null = null;

// Live metric pages contain generated markup only. Retain their DOM nodes so
// updates do not restart images, replace charts or discard keyboard focus.
// Forms and React-owned pages keep their own update paths.
export function updateLiveContent(root: HTMLElement, html: string): void {
  const template = sharedTemplate ?? (sharedTemplate = document.createElement("template"));
  template.innerHTML = html;
  patchChildren(root, template.content);
}

function key(node: Node): string | null {
  return node.nodeType === 1 ? (node as Element).getAttribute("data-row-key") : null;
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
  if (current.nodeType === 3) {
    if (current.nodeValue !== next.nodeValue) current.nodeValue = next.nodeValue;
    return;
  }
  if (current.nodeType === 1) {
    const curEl = current as Element;
    const nextEl = next as Element;
    if (curEl.isEqualNode(nextEl)) return;
    const isDetails = curEl.tagName === "DETAILS";
    const curAttrs = curEl.attributes;
    for (let i = curAttrs.length - 1; i >= 0; i--) {
      const name = curAttrs[i]!.name;
      // Disclosure state belongs to the reader, not the incoming sample.
      if (isDetails && name === "open") continue;
      if (!nextEl.hasAttribute(name)) curEl.removeAttribute(name);
    }
    const nextAttrs = nextEl.attributes;
    for (let i = 0; i < nextAttrs.length; i++) {
      const attribute = nextAttrs[i]!;
      if (isDetails && attribute.name === "open") continue;
      if (curEl.getAttribute(attribute.name) !== attribute.value) curEl.setAttribute(attribute.name, attribute.value);
    }
    if (curEl.childNodes.length === 1 && nextEl.childNodes.length === 1 && curEl.firstChild!.nodeType === 3 && nextEl.firstChild!.nodeType === 3) {
      if (curEl.firstChild!.nodeValue !== nextEl.firstChild!.nodeValue) curEl.firstChild!.nodeValue = nextEl.firstChild!.nodeValue;
      return;
    }
    patchChildren(curEl, nextEl);
  } else if (current.nodeValue !== next.nodeValue) {
    current.nodeValue = next.nodeValue;
  }
}

// CPU sorting often rotates groups of rows. Keep the longest ordered sequence
// in place instead of detaching almost the entire table on each sample.
function patchRows(current: Node, next: Node): void {
  const old = Array.from(current.childNodes);
  const rows = Array.from(next.childNodes);
  const byKey = new Map<string | null, number>();
  const oldKeys = new Array<string | null>(old.length);
  for (let i = 0; i < old.length; i++) {
    const k = key(old[i]!);
    oldKeys[i] = k;
    byKey.set(k, i);
  }
  const positions = new Int32Array(rows.length);
  const keptOld = new Uint8Array(old.length);
  for (let i = 0; i < rows.length; i++) {
    const idx = byKey.get(key(rows[i]!));
    if (idx !== undefined) {
      positions[i] = idx;
      keptOld[idx] = 1;
    } else {
      positions[i] = -1;
    }
  }
  const tails: number[] = [];
  const previous = new Int32Array(rows.length);
  for (let i = 0; i < positions.length; i++) {
    const pos = positions[i]!;
    if (pos < 0) continue;
    let low = 0, high = tails.length;
    while (low < high) {
      const middle = (low + high) >>> 1;
      if (positions[tails[middle]!]! < pos) low = middle + 1; else high = middle;
    }
    previous[i] = low ? tails[low - 1]! : -1;
    tails[low] = i;
  }
  const retained = new Uint8Array(rows.length);
  for (let i = tails.at(-1) ?? -1; i >= 0; i = previous[i]!) retained[i] = 1;
  for (let i = 0; i < old.length; i++) {
    if (!keptOld[i]) current.removeChild(old[i]!);
  }
  let anchor: Node | null = null;
  for (let i = rows.length - 1; i >= 0; i--) {
    const nextRow = rows[i]!;
    const oldIdx = positions[i]!;
    const row = oldIdx >= 0 ? old[oldIdx]! : nextRow;
    if (!retained[i]) current.insertBefore(row, anchor);
    if (row !== nextRow) patchNode(row, nextRow);
    anchor = row;
  }
}
