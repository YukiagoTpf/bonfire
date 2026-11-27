/**
 * Layout I's desktop keys (discussion 22, section 7). None is a single
 * letter, so typing in an input never fires one; none answers a card or
 * runs anything that cannot be undone. Keys the browser keeps for itself
 * (⌘W, ⌘T, ⌘N, ⌘1–9, ⌘L) are left alone. Which ones a browser really
 * lets through is unverified beyond Chromium on macOS.
 */
const MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform);

/** ⌘ on a Mac, Ctrl+ elsewhere. */
export const MOD = MAC ? "⌘" : "Ctrl+";
/** The Control key itself: ⌃ on a Mac, Ctrl+ elsewhere. */
export const CTRL = MAC ? "⌃" : "Ctrl+";

export type KeyAction =
  | { kind: "fire-keeper" }
  | { kind: "palette" }
  | { kind: "tab"; index: number }
  | { kind: "tab-step"; by: 1 | -1 }
  | { kind: "repo-step"; by: 1 | -1 }
  | { kind: "next-ask" }
  | { kind: "split"; to: "right" | "down" }
  | { kind: "focus"; to: "left" | "right" | "up" | "down" }
  | { kind: "zoom" }
  | { kind: "sidebar" }
  | { kind: "inspector" };

interface KeyLike {
  key: string;
  code: string;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
  isComposing?: boolean;
}

/** The action a key press asks for, or null. Pure, for the tests. */
export function keyAction(e: KeyLike, mac = MAC): KeyAction | null {
  if (e.isComposing) return null;
  const mod = mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  const ctrl = e.ctrlKey && !e.metaKey;
  const letter = e.code.startsWith("Key") ? e.code.slice(3) : "";
  if (mod && !e.altKey) {
    if (!e.shiftKey && letter === "J") return { kind: "fire-keeper" };
    if (!e.shiftKey && letter === "K") return { kind: "palette" };
    if (!e.shiftKey && letter === "B") return { kind: "sidebar" };
    if (!e.shiftKey && letter === "I") return { kind: "inspector" };
    if (e.code === "Backslash") return { kind: "split", to: e.shiftKey ? "down" : "right" };
    if (e.shiftKey && e.key === "Enter") return { kind: "zoom" };
  }
  if (ctrl && e.altKey && !e.shiftKey) {
    const arrows: Record<string, "left" | "right" | "up" | "down"> = { ArrowLeft: "left", ArrowRight: "right", ArrowUp: "up", ArrowDown: "down" };
    const to = arrows[e.key];
    if (to) return { kind: "focus", to };
  }
  if (ctrl && !e.altKey) {
    if (e.code === "BracketLeft") return e.shiftKey ? { kind: "repo-step", by: -1 } : { kind: "tab-step", by: -1 };
    if (e.code === "BracketRight") return e.shiftKey ? { kind: "repo-step", by: 1 } : { kind: "tab-step", by: 1 };
    if (!e.shiftKey && letter === "O") return { kind: "next-ask" };
    const digit = /^Digit([1-9])$/u.exec(e.code)?.[1];
    if (!e.shiftKey && digit) return { kind: "tab", index: Number(digit) - 1 };
  }
  return null;
}
