/**
 * Whether Enter in the composer sends (ui-guidelines 3.6): not while an
 * input method is still composing (pinyin not yet turned into characters).
 * Browsers disagree on how they report it, so all of these count:
 * `isComposing`, keyCode 229, our own compositionstart/end flag, and Safari's
 * Enter that arrives right after compositionend.
 */
export interface EnterKey {
  key: string;
  shiftKey: boolean;
  altKey: boolean;
  isComposing: boolean;
  keyCode: number;
  composing: boolean;
  msSinceCompositionEnd: number;
}

/** How long after compositionend a key still belongs to the input method, in ms (Safari sends compositionend first). */
export const COMPOSITION_GRACE_MS = 100;

/**
 * Whether a key still belongs to the input method: picking a candidate
 * with Enter, closing the candidate window with Esc (3.6). The same test
 * for every key the composer acts on.
 */
export function stillComposing(key: Pick<EnterKey, "isComposing" | "keyCode" | "composing" | "msSinceCompositionEnd">): boolean {
  return key.isComposing || key.keyCode === 229 || key.composing || key.msSinceCompositionEnd <= COMPOSITION_GRACE_MS;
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
  if (stillComposing(key)) return null;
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
export function escapeAction(key: Pick<EnterKey, "key" | "isComposing" | "keyCode" | "composing" | "msSinceCompositionEnd">, box: { line: boolean; canStop: boolean; canFold: boolean }): "interrupt" | "fold" | null {
  if (key.key !== "Escape" || stillComposing(key)) return null;
  if (box.line) return box.canFold ? "fold" : null;
  if (box.canStop) return "interrupt";
  return box.canFold ? "fold" : null;
}
