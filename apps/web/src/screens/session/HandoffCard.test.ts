import { describe, expect, it } from "vitest";

import { handoffSentAt, rememberHandoffSent, type HandoffBlock } from "./HandoffCard";

// docs/layout.md 12.4: once sent, a handoff card stays its one line, also after a remount.
describe("handoff cards", () => {
  const block: HandoffBlock = { kind: "handoff", id: "h-1", project: "acme-api", machine: "my-mac", text: "加索引" };

  it("remembers a card sent from this page by its identity", () => {
    expect(handoffSentAt(block)).toBeUndefined();
    rememberHandoffSent(block, 1000);
    expect(handoffSentAt({ ...block })).toBe(1000);
    expect(handoffSentAt({ ...block, id: "h-2" })).toBeUndefined();
  });

  it("takes the block's own time first", () => expect(handoffSentAt({ ...block, sentAt: 5 })).toBe(5));
});
