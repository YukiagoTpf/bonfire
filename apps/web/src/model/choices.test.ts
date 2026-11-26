import { describe, expect, it } from "vitest";

import { answerText, answered, choicesOf } from "./choices";

describe("choicesOf", () => {
  it("puts the recommended option first and drops the mark from its label (U4)", () => {
    const choices = choicesOf([
      { label: "GitHub Actions cache", description: "不用维护" },
      { label: "自建 S3 (Recommended)", description: "没有上限" },
      { label: "不缓存" },
    ]);
    expect(choices.map((c) => [c.label, c.recommended])).toEqual([
      ["自建 S3", true],
      ["GitHub Actions cache", false],
      ["不缓存", false],
    ]);
    expect(choices[0]?.detail).toBe("没有上限");
  });
  it("reads the Chinese mark and the protocol's flag too", () => {
    expect(choicesOf([{ label: "a" }, { label: "b（推荐）" }])[0]?.label).toBe("b");
    expect(choicesOf([{ label: "a" }, { label: "b", recommended: true }])[0]?.label).toBe("b");
  });
});

describe("answers", () => {
  it("joins picks and the user's own words", () => {
    expect(answerText([{ picked: ["iOS", "Android"], own: "" }, { picked: [], own: " 先不做 " }])).toBe("iOS、Android；先不做");
  });
  it("counts an answer only when something is picked or written", () => {
    expect(answered({ picked: [], own: "  " })).toBe(false);
    expect(answered({ picked: [], own: "x" })).toBe(true);
    expect(answered(undefined)).toBe(false);
  });
});
