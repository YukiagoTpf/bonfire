/**
 * Layout J's keys (discussion 22, section 7). ⌘ on a Mac is Ctrl
 * elsewhere; ⌃ on a Mac is Alt elsewhere, since Ctrl+1–9 and Ctrl+[ ]
 * belong to the browser there. Every one has a modifier: no single
 * letter while typing, and none answers a destructive command.
 */
export const MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform);

interface Mods {
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
}

/** ⌘ (Ctrl off a Mac). */
export const MOD = (e: Mods) => (MAC ? e.metaKey : e.ctrlKey);
export const MOD_HINT = MAC ? "⌘" : "Ctrl+";
/** For aria-keyshortcuts. */
export const MOD_ARIA = MAC ? "Meta" : "Control";

/** ⌃ (Alt off a Mac), for the tab and repo keys borrowed from a terminal multiplexer. */
export const CTL = (e: Mods) => (MAC ? e.ctrlKey && !e.metaKey : e.altKey && !e.ctrlKey);
export const CTL_HINT = MAC ? "⌃" : "Alt+";

/** Focus is where typing goes: a field, an editable block. */
export function typing(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && Boolean(target.closest("input, textarea, select, [contenteditable=''], [contenteditable='true']"));
}

/** Focus is in a dialog or a menu, which keep their own keys. */
export function inOverlay(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && Boolean(target.closest("[role='dialog'], [role='menu'], [role='listbox']"));
}
