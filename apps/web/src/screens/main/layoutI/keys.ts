/**
 * Layout I's desktop keys (ia-common rule 7): none is a single letter, so
 * typing in an input never fires one; none answers a card or runs anything
 * that cannot be undone. Tab keys (⌃1-9, ⌃[ / ⌃]) and split keys (⌘\) are
 * dropped with the tab bar.
 */
const MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform);

/** ⌘ on a Mac, Ctrl+ elsewhere. */
export const MOD = MAC ? "⌘" : "Ctrl+";

export type KeyAction =
  | { kind: "fire-keeper" }
  | { kind: "palette" }
  | { kind: "new-start" }
  | { kind: "repo-step"; by: 1 | -1 }
  | { kind: "next-ask" }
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
    if (!e.shiftKey && letter === "N") return { kind: "new-start" };
    if (!e.shiftKey && letter === "B") return { kind: "sidebar" };
    if (!e.shiftKey && letter === "I") return { kind: "inspector" };
  }
  if (ctrl && !e.altKey) {
    if (e.code === "BracketLeft" && e.shiftKey) return { kind: "repo-step", by: -1 };
    if (e.code === "BracketRight" && e.shiftKey) return { kind: "repo-step", by: 1 };
    if (!e.shiftKey && letter === "O") return { kind: "next-ask" };
  }
  return null;
}
