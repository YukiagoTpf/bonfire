import { describe, expect, it } from "vitest";

import { enterAction, enterSends, escapeAction } from "./enterToSend";

const enter = {
  key: "Enter",
  shiftKey: false,
  altKey: false,
  composing: false,
};

// ui-guidelines 3.6: the Enter that picks a pinyin candidate must not send.
describe("enterSends", () => {
  it("sends on a plain Enter", () => expect(enterSends(enter)).toBe(true));
  it("Shift+Enter is a new line", () => expect(enterSends({ ...enter, shiftKey: true })).toBe(false));
  it("Alt+Enter is a new line", () => expect(enterSends({ ...enter, altKey: true })).toBe(false));
  it("leaves Enter to the input method", () => expect(enterSends({ ...enter, composing: true })).toBe(false));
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
    expect(enterAction({ ...enter, altKey: true, composing: true }, true)).toBe(null);
  });
});

// 8.11, 8.13, 3.6: Esc interrupts only outside the input method, and a row's one-line box only folds.
describe("escapeAction", () => {
  const esc = { ...enter, key: "Escape" };
  const leader = { line: false, canStop: true, canFold: false };
  it("interrupts a running turn from the main box", () => expect(escapeAction(esc, leader)).toBe("interrupt"));
  it("leaves the Esc that closes the candidate window alone", () => {
    expect(escapeAction({ ...esc, composing: true }, leader)).toBe(null);
  });
  it("only folds a row's one-line 插话, even while the Leader works", () => {
    expect(escapeAction(esc, { line: true, canStop: true, canFold: true })).toBe("fold");
    expect(escapeAction(esc, { line: true, canStop: true, canFold: false })).toBe(null);
  });
  it("folds a box with nothing to interrupt", () => expect(escapeAction(esc, { line: false, canStop: false, canFold: true })).toBe("fold"));
  it("other keys do nothing", () => expect(escapeAction({ ...esc, key: "Enter" }, leader)).toBe(null));
});
