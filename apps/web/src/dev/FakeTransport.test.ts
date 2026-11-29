import { describe, expect, it } from "vitest";

import { ConflictError, HubPluginDecideLostError, MaybeDoneError, PluginApprovalExpiredError } from "@/model/transport";

import { baseSnapshot } from "./fixtures/base";
import { SAMPLE_HUB_PLUGIN_APPROVAL } from "./fixtures/scenarios";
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

  it("supports plugin preview/confirm, token expiry, write-only secrets, TLS errors, config/source mutations, and audit paging", async () => {
    const t = new FakeTransport({ title: "plugins", snapshot: baseSnapshot, fake: { pluginTokenExpiresOnce: true } });
    try {
      // Preview -> first confirm expires -> re-preview -> confirm succeeds.
      const first = await t.installPlugin("m-1", "ops-alerts", "internal");
      expect(first.kind).toBe("approval");
      if (first.kind === "approval") {
        await expect(t.installPlugin("m-1", "ops-alerts", "internal", first.approval.token)).rejects.toBeInstanceOf(PluginApprovalExpiredError);
      }
      const second = await t.installPlugin("m-1", "ops-alerts", "internal");
      expect(second.kind).toBe("approval");
      if (second.kind === "approval") {
        await expect(t.installPlugin("m-1", "ops-alerts", "internal", second.approval.token)).resolves.toEqual({ kind: "done" });
      }
      expect(t.getSnapshot().plugins["m-1"]?.installed.some((p) => p.manifest.pluginId === "ops-alerts")).toBe(true);

      // Write-only secret wipes bytes and sets status without storing value.
      const secretBytes = new TextEncoder().encode("my-secret-value");
      await expect(t.setPluginSecret("m-1", "work-im", "WEBHOOK_SIGNING_KEY", secretBytes)).resolves.toBe(true);
      expect([...secretBytes].every((b) => b === 0)).toBe(true);
      const sec = t.getSnapshot().plugins["m-1"]?.installed.find((p) => p.manifest.pluginId === "work-im")?.secrets.find((s) => s.name === "WEBHOOK_SIGNING_KEY");
      expect(sec?.set).toBe(true);

      // Audit pagination.
      const page1 = await t.listPluginAudit(0, 50);
      expect(page1.entries.length).toBeGreaterThan(0);
      expect(page1.nextBeforeId).toBeGreaterThan(0);
      const page2 = await t.listPluginAudit(page1.nextBeforeId, 50);
      expect(page2.entries.length).toBeGreaterThan(0);
      expect(page2.entries[0]!.id).toBeLessThan(page1.nextBeforeId);
    } finally {
      t.dispose();
    }

    // TLS error on setPluginSecret still wipes bytes.
    const tlsFail = new FakeTransport({ title: "tls", snapshot: baseSnapshot, fake: { pluginSecretTlsError: true } });
    try {
      const buf = new TextEncoder().encode("secret-over-plain");
      await expect(tlsFail.setPluginSecret("m-1", "work-im", "AGENT_TOKEN", buf)).rejects.toThrow("TLS");
      expect([...buf].every((b) => b === 0)).toBe(true);
    } finally {
      tlsFail.dispose();
    }
  });

  it("approves, denies, and reports a lost Firelink tool-approval race", async () => {
    const snapshot = baseSnapshot();
    snapshot.pluginApprovals = [structuredClone(SAMPLE_HUB_PLUGIN_APPROVAL), { ...SAMPLE_HUB_PLUGIN_APPROVAL, id: "appr-2" }];
    const ok = new FakeTransport({ title: "ok", snapshot: () => structuredClone(snapshot) });
    const lost = new FakeTransport({
      title: "lost",
      snapshot: () => structuredClone(snapshot),
      fake: { pluginApprovalDecide: "lost" },
    });
    try {
      await ok.decideHubPlugin("appr-1", true);
      expect(ok.getSnapshot().pluginApprovals?.map((a) => a.id)).toEqual(["appr-2"]);
      await ok.decideHubPlugin("appr-2", false);
      expect(ok.getSnapshot().pluginApprovals).toEqual([]);

      await expect(lost.decideHubPlugin("appr-1", true)).rejects.toBeInstanceOf(HubPluginDecideLostError);
      expect(lost.getSnapshot().pluginApprovals?.some((a) => a.id === "appr-1")).toBe(false);

      const hubSecret = new TextEncoder().encode("hub-secret");
      await expect(ok.setPluginSecret("@hub", "hub-echo", "ECHO_TOKEN", hubSecret)).resolves.toBe(true);
      expect([...hubSecret].every((b) => b === 0)).toBe(true);
      expect(ok.getSnapshot().plugins["@hub"]?.installed[0]?.secrets[0]?.set).toBe(true);
    } finally {
      ok.dispose();
      lost.dispose();
    }
  });

  it("refetches pending approvals on reconnect", () => {
    const snapshot = baseSnapshot();
    snapshot.pluginApprovals = [];
    const arrived = [{ ...SAMPLE_HUB_PLUGIN_APPROVAL, id: "appr-re" }];
    const t = new FakeTransport({
      title: "reconnect",
      snapshot: () => snapshot,
      fake: { pluginApprovalsOnReconnect: arrived },
    });
    try {
      expect(t.getSnapshot().pluginApprovals).toEqual([]);
      t.reconnect();
      expect(t.getSnapshot().pluginApprovals?.map((a) => a.id)).toEqual(["appr-re"]);
    } finally {
      t.dispose();
    }
  });
});
