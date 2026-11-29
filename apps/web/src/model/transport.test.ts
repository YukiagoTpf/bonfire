import { describe, expect, it } from "vitest";

import { appendWithdrawn, failureText, MaybeDoneError, putBack } from "./transport";

// Round 2, 1: words that may have reached the agent are not put back in the box as if unsent.
describe("after a failed send", () => {
  it("puts the words back only when they surely did not go", () => {
    expect(putBack(new Error("那台电脑离线了"))).toBe(true);
    expect(putBack(new MaybeDoneError("可能已经发出去了"))).toBe(false);
  });
  it("says a maybe in its own words", () => {
    expect(failureText("没发出去", new MaybeDoneError("可能已经发出去了"))).toBe("可能已经发出去了");
    expect(failureText("没发出去", new Error("那台电脑离线了"))).toBe("没发出去：那台电脑离线了");
  });
  it("puts a withdrawn message back into the box without clobbering an unsaved draft", () => {
    expect(appendWithdrawn("", "withdrawn message")).toBe("withdrawn message");
    expect(appendWithdrawn("unsaved draft", "withdrawn message")).toBe("unsaved draft\nwithdrawn message");
    expect(appendWithdrawn("unsaved draft", "")).toBe("unsaved draft");
  });
});
