import { describe, expect, it } from "vitest";

import { enterAction, enterSends } from "./enterToSend";

const enter = {
  key: "Enter",
  shiftKey: false,
  altKey: false,
  isComposing: false,
  keyCode: 13,
  composing: false,
  msSinceCompositionEnd: 10_000,
};

// ui-guidelines 3.6: the Enter that picks a pinyin candidate must not send.
describe("enterSends", () => {
  it("sends on a plain Enter", () => expect(enterSends(enter)).toBe(true));
  it("Shift+Enter is a new line", () => expect(enterSends({ ...enter, shiftKey: true })).toBe(false));
  it("Alt+Enter is a new line", () => expect(enterSends({ ...enter, altKey: true })).toBe(false));
  it("not while the input method composes (isComposing)", () => expect(enterSends({ ...enter, isComposing: true })).toBe(false));
  it("not on keyCode 229 (Chrome, Edge while composing)", () => expect(enterSends({ ...enter, keyCode: 229 })).toBe(false));
  it("not between compositionstart and compositionend", () => expect(enterSends({ ...enter, composing: true })).toBe(false));
  it("not on Safari's Enter right after compositionend", () => expect(enterSends({ ...enter, msSinceCompositionEnd: 5 })).toBe(false));
  it("other keys never send", () => expect(enterSends({ ...enter, key: "a" })).toBe(false));
});

// ui-guidelines 8.13: ⌥Enter sends the other way only when there is one.
describe("enterAction", () => {
  it("Enter sends; ⌥Enter sends the other way when the agent takes both", () => {
    expect(enterAction(enter, true)).toBe("send");
    expect(enterAction({ ...enter, altKey: true }, true)).toBe("send-other");
  });
  it("⌥Enter is a new line otherwise, and never while composing", () => {
    expect(enterAction({ ...enter, altKey: true }, false)).toBe(null);
    expect(enterAction({ ...enter, altKey: true, isComposing: true }, true)).toBe(null);
  });
});
