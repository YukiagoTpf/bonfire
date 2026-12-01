import { describe, expect, it } from "vitest";

import { DraftId } from "./messageId";

// H3: a retry of the same words keeps its id, so the hub and the daemon type it once (docs/protocol.md §8.1).
describe("DraftId", () => {
  it("keeps the id for a retry of the same attachment-only draft", () => {
    let n = 0;
    const ids = new DraftId(() => `id-${++n}`);
    expect(ids.for("", ["blob-a"])).toBe("id-1");
    expect(ids.for("", ["blob-a"])).toBe("id-1");
    expect(ids.for("", ["blob-b"])).toBe("id-2");
    expect(ids.for("", ["blob-b", "blob-a"])).toBe("id-3");
    expect(ids.for("text", ["blob-b", "blob-a"])).toBe("id-4");
  });

  it("keeps one id while the same words are sent again, a new one for new words or once sent", () => {
    let n = 0;
    const ids = new DraftId(() => `id-${++n}`);
    expect(ids.for("hello")).toBe("id-1");
    expect(ids.for("hello")).toBe("id-1");
    expect(ids.for("hello, again")).toBe("id-2");
    ids.sent();
    expect(ids.for("hello, again")).toBe("id-3");
  });
});
