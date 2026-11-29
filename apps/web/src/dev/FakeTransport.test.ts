import { describe, expect, it } from "vitest";

import { baseSnapshot } from "./fixtures/base";
import { FakeTransport } from "./FakeTransport";

// Round 2, 7: a refused send does not use up its message id, or the retry silently does nothing.
describe("FakeTransport", () => {
  it("records a message id only once the message got through", async () => {
    const snapshot = baseSnapshot();
    const busy = snapshot.sessions.find((s) => s.attention === "working" && !s.caps.steer);
    if (!busy) throw new Error("the fixtures have no busy session that cannot steer");
    const t = new FakeTransport({ title: "test", snapshot: () => snapshot });
    try {
      await expect(t.send(busy.id, "now please", "steer", "m1")).rejects.toThrow();
      const before = t.getSnapshot().details[busy.id]?.queued.length ?? 0;
      await t.send(busy.id, "now please", "after_turn", "m1");
      expect(t.getSnapshot().details[busy.id]?.queued.length).toBe(before + 1);
    } finally {
      t.dispose();
    }
  });
});
