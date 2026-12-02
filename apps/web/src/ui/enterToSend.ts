export interface EnterKey {
  key: string;
  shiftKey: boolean;
  altKey: boolean;
  /** The input method owns this key (ui-guidelines 3.6). */
  composing: boolean;
}

export function enterSends(key: EnterKey): boolean {
  return enterAction(key, false) === "send";
}

/**
 * What Enter does in the composer: send, send the other way (⌥Enter
 * while the agent works and takes both ways, ui-guidelines 8.13), or
 * nothing (a new line, or the input method's Enter, 3.6).
 */
export function enterAction(key: EnterKey, altSends: boolean): "send" | "send-other" | null {
  if (key.key !== "Enter" || key.shiftKey) return null;
  if (key.composing) return null;
  if (key.altKey) return altSends ? "send-other" : null;
  return "send";
}

/**
 * What Esc does in a composer (ui-guidelines 8.11, 8.13): nothing while
 * the input method composes (Esc there closes the candidate window, 3.6);
 * in a one-line box (a row's 插话) it only folds the box, interrupting is
 * that box's button; otherwise it interrupts a running turn when it can,
 * else folds the box when there is one to fold.
 */
export function escapeAction(key: Pick<EnterKey, "key" | "composing">, box: { line: boolean; canStop: boolean; canFold: boolean }): "interrupt" | "fold" | null {
  if (key.key !== "Escape" || key.composing) return null;
  if (box.line) return box.canFold ? "fold" : null;
  if (box.canStop) return "interrupt";
  return box.canFold ? "fold" : null;
}
