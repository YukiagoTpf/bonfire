import { describe, expect, it } from "vitest";

import { baseSnapshot, minutesAgo } from "@/dev/fixtures/base";

import { pinnedItems } from "./PinnedAsk";

const hub = baseSnapshot();

// A question in words gets a fresh card each time it is asked, so a new one
// while the session stays waiting never shows the old 「已回答：…」 (5.11).
describe("pinnedItems", () => {
  it("keys a question asked in words by the question", () => {
    const asker = hub.sessions.find((s) => s.attention === "waiting" && s.escalation && !s.escalation.card);
    if (!asker?.escalation) throw new Error("fixture changed: no question asked in words");
    const first = pinnedItems(hub, asker).find((i) => i.kind === "message");
    const again = { ...asker, escalation: { ...asker.escalation, text: "换个问题：要不要先发 staging？", at: minutesAgo(0) } };
    const second = pinnedItems(hub, again).find((i) => i.kind === "message");
    expect(first).toBeDefined();
    expect(second).toBeDefined();
    expect(second?.key).not.toBe(first?.key);
    // The same question keeps its key, so a re-render does not reset the answer.
    expect(pinnedItems(hub, asker).find((i) => i.kind === "message")?.key).toBe(first?.key);
  });
});
