import { describe, expect, it } from "vitest";

import { composerIsCompact } from "./compactControls";

describe("composerIsCompact", () => {
  it("folds on short windows", () => {
    expect(composerIsCompact({ width: 416, height: 657 })).toBe(true);
    expect(composerIsCompact({ width: 816, height: 616 })).toBe(true);
    expect(composerIsCompact({ width: 1280, height: 699 })).toBe(true);
  });
  it("folds in columns 400 to 500 wide", () => {
    expect(composerIsCompact({ width: 402, height: 874 })).toBe(true);
    expect(composerIsCompact({ width: 500, height: 900 })).toBe(true);
  });
  it("keeps the pills elsewhere", () => {
    expect(composerIsCompact({ width: 390, height: 844 })).toBe(false);
    expect(composerIsCompact({ width: 820, height: 900 })).toBe(false);
    expect(composerIsCompact({ width: 1440, height: 900 })).toBe(false);
    expect(composerIsCompact({ width: 0, height: 0 })).toBe(false);
  });
});
