import { describe, expect, it } from "vitest";

import { preservedScrollTop } from "./EarlierTurns";

describe("preservedScrollTop", () => {
  it("shifts scrollTop by the prepended height so the same turn stays in view", () => {
    expect(preservedScrollTop({ scrollTop: 0, scrollHeight: 1200 }, 1680)).toBe(480);
    expect(preservedScrollTop({ scrollTop: 120, scrollHeight: 1200 }, 1500)).toBe(420);
  });

  it("handles height shrinking (e.g. top button removed) without going negative", () => {
    expect(preservedScrollTop({ scrollTop: 100, scrollHeight: 1200 }, 1164)).toBe(64);
    expect(preservedScrollTop({ scrollTop: 10, scrollHeight: 1200 }, 1164)).toBe(0);
  });
});
