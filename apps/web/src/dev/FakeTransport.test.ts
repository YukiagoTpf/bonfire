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

  it("lists models on demand and respects failActions/failModels", async () => {
    const snapshot = baseSnapshot();
    const s = snapshot.sessions.find((x) => x.id === "claude:l-login")!;
    const ok = new FakeTransport({ title: "test", snapshot: () => snapshot });
    const failing = new FakeTransport({ title: "fail", snapshot: () => snapshot, fake: { failModels: true } });
    try {
      const models = await ok.listModels(s.id);
      expect(models.map((m) => m.value)).toEqual(s.models);
      expect(models.find((m) => m.current)?.value).toBe(s.model);
      await expect(failing.listModels(s.id)).rejects.toThrow(/Firelink/u);
    } finally {
      ok.dispose();
      failing.dispose();
    }
  });

  it("pages earlier turns in FakeTransport and clears hasEarlier at the end", async () => {
    const snapshot = baseSnapshot();
    const id = "claude:l-login";
    snapshot.details[id]!.hasEarlier = true;
    const t = new FakeTransport({
      title: "earlier",
      snapshot: () => snapshot,
      fake: {
        earlier: {
          [id]: [[{ id: "old-1", cause: "you", prompt: "earlier turn", startedAt: 1000, endedAt: 2000, state: "done", blocks: [{ kind: "text", id: "ot-1", text: "ok" }] }]],
        },
      },
    });
    try {
      expect(t.getSnapshot().details[id]!.hasEarlier).toBe(true);
      await t.loadEarlier(id);
      expect(t.getSnapshot().details[id]!.turns[0]?.id).toBe("old-1");
      expect(t.getSnapshot().details[id]!.hasEarlier).toBe(false);
    } finally {
      t.dispose();
    }
  });

  it("withdrawQueued returns the withdrawn message's text", async () => {
    const snapshot = baseSnapshot();
    const id = "claude:l-login";
    const first = snapshot.details[id]!.queued[0]!;
    const t = new FakeTransport({ title: "withdraw", snapshot: () => snapshot });
    try {
      const taken = await t.withdrawQueued(id, first.id);
      expect(taken).toBe(first.text);
      expect(t.getSnapshot().details[id]!.queued.some((q) => q.id === first.id)).toBe(false);
    } finally {
      t.dispose();
    }
  });
});
