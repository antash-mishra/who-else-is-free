// A tiny view layer: build a tree with h(), then patch() the live page to match
// it. Text always goes in as text nodes, so names and messages can't add markup.

const SVG_NS = 'http://www.w3.org/2000/svg';
const keys = new WeakMap();

/**
 * Creates an element. `key` identifies it between renders, `false`/`null`
 * attributes are left out and `true` ones are empty, except aria-* attributes,
 * which spell out true and false. Empty children (null, false, '') are skipped.
 */
export function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs)) {
    if (name === 'key') keys.set(el, String(value));
    else if (name.startsWith('aria-') && value != null) el.setAttribute(name, String(value));
    else if (value != null && value !== false) el.setAttribute(name, value === true ? '' : value);
  }
  el.append(
    ...children.flat(Infinity).filter((child) => child != null && child !== false && child !== ''),
  );
  return el;
}

/** An icon from the symbols in index.html. */
export function icon(name, size) {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('aria-hidden', 'true');
  if (size) {
    svg.setAttribute('width', size);
    svg.setAttribute('height', size);
  }
  const use = document.createElementNS(SVG_NS, 'use');
  use.setAttribute('href', `#i-${name}`);
  svg.append(use);
  return svg;
}

function canReuse(live, next) {
  return (
    live.nodeType === next.nodeType &&
    live.nodeName === next.nodeName &&
    keys.get(live) === keys.get(next)
  );
}

function patchNode(live, next) {
  if (live.nodeType === Node.TEXT_NODE) {
    if (live.data !== next.data) live.data = next.data;
    return;
  }
  for (const { name } of [...live.attributes]) {
    if (!next.hasAttribute(name)) live.removeAttribute(name);
  }
  for (const { name, value } of [...next.attributes]) {
    if (live.getAttribute(name) !== value) live.setAttribute(name, value);
  }
  patchChildren(live, [...next.childNodes]);
  if (live.nodeName === 'SELECT' && live.value !== live.dataset.value) {
    live.value = live.dataset.value;
  }
}

function patchChildren(parent, wanted) {
  const wantedKeys = new Set(wanted.map((node) => keys.get(node)).filter(Boolean));
  const keyed = new Map();
  for (const node of [...parent.childNodes]) {
    const key = keys.get(node);
    if (!key) continue;
    if (wantedKeys.has(key)) keyed.set(key, node);
    else node.remove();
  }
  let cursor = parent.firstChild;
  for (const next of wanted) {
    const live = keys.has(next) ? keyed.get(keys.get(next)) : cursor;
    if (!live || !canReuse(live, next)) {
      parent.insertBefore(next, cursor);
      continue;
    }
    if (live === cursor) cursor = cursor.nextSibling;
    else parent.insertBefore(live, cursor);
    patchNode(live, next);
  }
  while (cursor) {
    const extra = cursor;
    cursor = cursor.nextSibling;
    extra.remove();
  }
}

/**
 * Makes root's children match `wanted`, keeping live elements so that focus,
 * scroll positions and typed text survive.
 */
export function patch(root, wanted) {
  const focused = document.activeElement;
  patchChildren(root, wanted);
  // Moving an element in the page drops its focus.
  if (focused !== document.activeElement && focused?.isConnected && root.contains(focused)) {
    focused.focus({ preventScroll: true });
  }
}
