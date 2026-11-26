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
  if (key.isComposing || key.keyCode === 229 || key.composing || key.msSinceCompositionEnd <= 50) return null;
  if (key.altKey) return altSends ? "send-other" : null;
  return "send";
}
