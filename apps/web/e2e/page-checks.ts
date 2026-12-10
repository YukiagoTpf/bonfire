// What the scan looks for on one rendered state, run inside the page.
// Self-contained: Playwright serialises the function into the browser.
// oxlint-disable unicorn/consistent-function-scoping -- page.evaluate sends inspectPage alone, so its helpers must live inside it

export interface PageFindings {
  /** How far the page is wider than the window, px (> 0 scrolls sideways). */
  overflow: number;
  /** Siblings whose boxes cross: text or controls drawn over each other. */
  overlaps: string[];
  /** Text cut off without an ellipsis or a line clamp. */
  clipped: string[];
  /** English words the user sees, with a little of the text around them. */
  words: Array<{ word: string; text: string }>;
}

export function inspectPage(): PageFindings {
  const describe = (el: Element): string => {
    const id = el.getAttribute("aria-label") ?? (el.textContent ?? "").trim().slice(0, 40);
    return `<${el.tagName.toLowerCase()}${el.className && typeof el.className === "string" ? ` class="${el.className.slice(0, 60)}"` : ""}> ${id}`;
  };
  const shown = (el: Element): boolean => {
    if (!el.checkVisibility({ visibilityProperty: true, opacityProperty: true })) return false;
    const r = el.getBoundingClientRect();
    return r.width > 1 && r.height > 1;
  };
  const inFlow = (el: Element): boolean => {
    const style = getComputedStyle(el);
    return style.position !== "absolute" && style.position !== "fixed";
  };
  // Inline boxes in running text (a `code` span, a link) reach into the
  // lines above and below by their padding; that is how text sets, not
  // an overlap.
  const boxed = (el: Element): boolean => getComputedStyle(el).display !== "inline";

  // Boxes in the normal flow must not cross by more than a pixel.
  const overlaps: string[] = [];
  for (const parent of document.body.querySelectorAll("*")) {
    // An icon's shapes are drawn over each other on purpose.
    if (parent.closest("svg")) continue;
    const kids = [...parent.children].filter((k) => inFlow(k) && boxed(k) && shown(k));
    if (kids.length < 2 || kids.length > 80) continue;
    const boxes = kids.map((k) => k.getBoundingClientRect());
    for (let i = 0; i < kids.length; i++) {
      for (let j = i + 1; j < kids.length; j++) {
        const a = boxes[i];
        const b = boxes[j];
        if (!a || !b) continue;
        const x = Math.min(a.right, b.right) - Math.max(a.left, b.left);
        const y = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
        if (x > 1 && y > 1) overlaps.push(`${describe(kids[i] as Element)}  ×  ${describe(kids[j] as Element)}`);
      }
    }
  }

  // Text cut off: overflowing its box where neither an ellipsis nor a line clamp says so.
  const clipped: string[] = [];
  for (const el of document.body.querySelectorAll("*")) {
    const hasText = [...el.childNodes].some((n) => n.nodeType === Node.TEXT_NODE && (n.textContent ?? "").trim());
    if (!hasText || !shown(el)) continue;
    const style = getComputedStyle(el);
    const cutsX = style.overflowX === "hidden" || style.overflowX === "clip";
    const cutsY = style.overflowY === "hidden" || style.overflowY === "clip";
    const ellipsis = style.textOverflow === "ellipsis";
    const clamp = style.webkitLineClamp !== "none" && style.webkitLineClamp !== "";
    if (cutsX && !ellipsis && el.scrollWidth > el.clientWidth + 1) clipped.push(`${describe(el)} (sideways)`);
    else if (cutsY && !clamp && el.scrollHeight > el.clientHeight + 1) clipped.push(`${describe(el)} (bottom)`);
  }

  // English the user sees: visible text and placeholders, not code, not
  // decoration, not screen-reader-only text, not the gallery's own notes.
  const words: Array<{ word: string; text: string }> = [];
  const skip = "pre, code, .font-mono, svg, [aria-hidden='true'], [data-dev-note]";
  const take = (text: string) => {
    for (const word of text.match(/[A-Za-z][A-Za-z0-9]*(?:'[A-Za-z]+)?/gu) ?? []) words.push({ word, text: text.trim().slice(0, 60) });
  };
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const parent = node.parentElement;
    if (!parent || parent.closest(skip) || !shown(parent)) continue;
    take(node.textContent ?? "");
  }
  for (const field of document.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("input[placeholder], textarea[placeholder]")) {
    if (shown(field) && !field.closest(skip)) take(field.placeholder);
  }

  return { overflow: document.documentElement.scrollWidth - window.innerWidth, overlaps, clipped, words };
}

// Also self-contained for page.evaluate. Native lists and explicit list
// containers form independent groups, including lists inside other rows.
export function inspectLayout(coarse: boolean) {
  const listSelector = "ul, ol, [role=list], [data-list]";
  const rowSelector = "li, [role=listitem], [data-list-row]";
  const rendered = (el: Element) =>
    el.checkVisibility({ visibilityProperty: true, opacityProperty: true }) && el.getBoundingClientRect().height > 0;
  const lists = new Map<Element, Array<{ title: string; x: number; leading: number }>>();
  for (const title of document.querySelectorAll("[data-row-title]")) {
    const list = title.closest(listSelector);
    const row = title.closest(rowSelector);
    if (!list || !row || row.closest(listSelector) !== list || !rendered(title)) continue;
    const leading = [...row.querySelectorAll("[data-row-leading]")].find((slot) => slot.closest(rowSelector) === row);
    const rows = lists.get(list) ?? [];
    rows.push({
      title: (title.textContent ?? "").trim().slice(0, 40),
      x: title.getBoundingClientRect().left,
      leading: leading?.getBoundingClientRect().width ?? 0,
    });
    lists.set(list, rows);
  }

  const alignment: string[] = [];
  for (const [list, rows] of lists) {
    for (const [key, label] of [["x", "title x"], ["leading", "leading width"]] as const) {
      if (rows.length < 2) continue;
      const min = rows.reduce((a, b) => a[key] <= b[key] ? a : b);
      const max = rows.reduce((a, b) => a[key] >= b[key] ? a : b);
      if (max[key] - min[key] <= 0.5) continue;
      const name = list.getAttribute("data-list") || list.getAttribute("aria-label") ||
        list.closest("section[aria-label]")?.getAttribute("aria-label") || list.tagName.toLowerCase();
      alignment.push(`${name}: ${label} spans ${min[key].toFixed(2)}–${max[key].toFixed(2)}px (「${min.title}」 / 「${max.title}」)`);
    }
  }

  const scrollbars: string[] = [];
  if (coarse) {
    for (const el of document.querySelectorAll("[data-overlay-scrollbar], [role=scrollbar]")) {
      if (rendered(el) && el.getBoundingClientRect().width > 0) {
        scrollbars.push(`${el.getAttribute("aria-label") || el.id || el.tagName.toLowerCase()}: visible overlay scrollbar`);
      }
    }
    const root = document.scrollingElement;
    const scrolls = (overflow: string, scrollSize: number, clientSize: number, stable: boolean) =>
      overflow === "scroll" || ((overflow === "auto" || overflow === "overlay") && (scrollSize > clientSize || stable));
    for (const el of document.querySelectorAll("html, body, body *")) {
      if (!(el instanceof HTMLElement) || !rendered(el)) continue;
      const style = getComputedStyle(el);
      if (style.scrollbarWidth === "none") continue;
      const stable = style.scrollbarGutter.includes("stable");
      const isRoot = el === root;
      const vertical = isRoot
        ? window.innerWidth - el.clientWidth
        : el.offsetWidth - el.clientWidth - parseFloat(style.borderLeftWidth) - parseFloat(style.borderRightWidth);
      const horizontal = isRoot
        ? window.innerHeight - el.clientHeight
        : el.offsetHeight - el.clientHeight - parseFloat(style.borderTopWidth) - parseFloat(style.borderBottomWidth);
      // At the viewport, visible overflow behaves as auto. Offsets are
      // integer-rounded, so ignore residual sub-pixel borders.
      const y = scrolls(isRoot && style.overflowY === "visible" ? "auto" : style.overflowY, el.scrollHeight, el.clientHeight, stable);
      const x = scrolls(isRoot && style.overflowX === "visible" ? "auto" : style.overflowX, el.scrollWidth, el.clientWidth, false);
      const name = el.getAttribute("aria-label") || el.id || el.tagName.toLowerCase();
      if (y && vertical >= 1) scrollbars.push(`${name}: vertical scrollbar/gutter ${vertical}px`);
      if (x && horizontal >= 1) scrollbars.push(`${name}: horizontal scrollbar ${horizontal}px`);
    }
  }
  return { alignment, scrollbars };
}
