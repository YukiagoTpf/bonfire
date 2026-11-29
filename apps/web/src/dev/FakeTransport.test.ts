import { describe, expect, it } from "vitest";

import { ConflictError, MaybeDoneError } from "@/model/transport";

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

  it("supports L3 ledger entry add, paging, note conflict, rename/merge, Fire Keeper start, and handoff confirm", async () => {
    const snapshot = baseSnapshot();
    const t = new FakeTransport({ title: "l3", snapshot: () => snapshot, fake: { conflictNoteIds: ["ln-1"] } });
    try {
      const added = await t.addLedgerEntry("acme-api", "手动记一条验证");
      expect(t.getSnapshot().ledgers["acme-api"]?.entries[0]?.id).toBe(added.id);

      await t.loadMoreLedger("acme-api");
      expect(t.getSnapshot().ledgers["acme-api"]?.moreBefore).toBe(false);

      await expect(
        t.saveLedgerNote("acme-api", { id: "ln-1", kind: "decision", title: "x", body: "y", rev: 2, reviewed: true }),
      ).rejects.toBeInstanceOf(ConflictError);
      const latest = await t.fetchLedgerNotes("acme-api");
      const updatedRev = latest.find((n) => n.id === "ln-1")!.rev;
      expect(updatedRev).toBe(3);
      const saved = await t.saveLedgerNote("acme-api", {
        id: "ln-1",
        kind: "decision",
        title: "数据库调用一律 2 秒超时",
        body: "合并后内容",
        rev: updatedRev,
        reviewed: true,
      });
      expect(saved.rev).toBe(4);
      expect(saved.reviewed).toBe(true);

      const confirmed = await t.confirmHandoff("fk-handoff-draft");
      expect(confirmed.state).toBe("sent");

      await expect(t.startFireKeeper({ machineId: "m-1", envId: "native", launcher: "claude-default" })).rejects.toBeInstanceOf(
        ConflictError,
      );

      await t.renameProject("notes", "reading-notes");
      expect(t.getSnapshot().projects.find((p) => p.id === "notes")?.name).toBe("reading-notes");
      await t.mergeProjects("notes", "acme-api");
      expect(t.getSnapshot().projects.some((p) => p.id === "notes")).toBe(false);
      expect(t.getSnapshot().ledgers["notes"]?.mergedInto).toBe("acme-api");
    } finally {
      t.dispose();
    }

    const maybe = new FakeTransport({ title: "maybe", snapshot: baseSnapshot, fake: { handoffMaybeDone: true } });
    try {
      await expect(maybe.confirmHandoff("fk-handoff-draft")).rejects.toBeInstanceOf(MaybeDoneError);
    } finally {
      maybe.dispose();
    }
  });

  it("uploads and deletes the Fire Keeper avatar and enforces owner role", async () => {
    const owner = new FakeTransport({ title: "owner", snapshot: baseSnapshot });
    try {
      expect(owner.getSnapshot().fireKeeperAvatar).toBeUndefined();
      await owner.uploadFireKeeperAvatar(new Blob([new Uint8Array([137, 80, 78, 71])], { type: "image/png" }));
      expect(owner.getSnapshot().fireKeeperAvatar?.url).toMatch(/^data:image\/png;base64,/u);
      await owner.deleteFireKeeperAvatar();
      expect(owner.getSnapshot().fireKeeperAvatar).toBeUndefined();
    } finally {
      owner.dispose();
    }

    const limited = new FakeTransport({
      title: "limited",
      snapshot: () => {
        const s = baseSnapshot();
        s.hub = { ...s.hub, role: "limited" };
        return s;
      },
    });
    try {
      await expect(limited.uploadFireKeeperAvatar(new Blob([new Uint8Array([1])], { type: "image/png" }))).rejects.toThrow("owner");
      await expect(limited.deleteFireKeeperAvatar()).rejects.toThrow("owner");
    } finally {
      limited.dispose();
    }
  });
});
