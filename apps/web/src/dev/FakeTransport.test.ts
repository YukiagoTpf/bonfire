import { describe, expect, it, vi } from "vitest";

import { ConflictError, HostUnavailableError, HubPluginDecideLostError, MaybeDoneError, PluginApprovalExpiredError, SendUnconfirmedError } from "@/model/transport";

import { NOW, baseSnapshot } from "./fixtures/base";
import { SAMPLE_HUB_PLUGIN_APPROVAL, SCENARIOS } from "./fixtures/scenarios";
import { FakeTransport } from "./FakeTransport";

// Round 2, 7: a refused send does not use up its message id, or the retry silently does nothing.
describe("FakeTransport", () => {
  const streamSessionId = "claude:l-login";

  function scriptedTransport() {
    const fake = {
      failActions: false,
      stream: {
        sessionId: streamSessionId,
        chunks: [
          { target: "thinking", afterMs: 300, text: "Checking the slow query." },
          { target: "output", afterMs: 400, command: "go test ./internal/session", text: "=== RUN   TestExpiry\n" },
          { target: "output", afterMs: 1000, command: "go test ./internal/session", text: "--- PASS: TestExpiry\n" },
          { target: "text", afterMs: 500, text: "\x60\x60\x60go\n" },
          { target: "text", afterMs: 1600, text: "const timeout = 2\n\x60\x60\x60\n" },
        ] as const,
      },
    };
    return new FakeTransport({
      title: "test stream",
      fake,
      snapshot: () => {
        const snapshot = baseSnapshot();
        snapshot.details[streamSessionId]!.turns = [{
          id: "stream-turn",
          cause: "you",
          prompt: "Check the slow query.",
          startedAt: NOW - 4000,
          state: "running",
          blocks: [{ kind: "thinking", id: "thought", text: "", seconds: 0, streaming: true }],
        }];
        snapshot.details[streamSessionId]!.queued = [];
        return snapshot;
      },
    });
  }

  it("grows thinking, one running tool and an open code fence in order", async () => {
    vi.useFakeTimers();
    const t = scriptedTransport();
    const turn = () => t.getSnapshot().details[streamSessionId]!.turns.at(-1)!;
    try {
      t.subscribe(() => undefined);
      t.subscribe(() => undefined);
      await vi.advanceTimersByTimeAsync(299);
      expect(t.getSnapshot().now).toBe(NOW);
      expect(turn().blocks).toHaveLength(1);
      await vi.advanceTimersByTimeAsync(1);
      expect(turn().blocks[0]).toMatchObject({ id: "thought", text: "Checking the slow query.", streaming: true });

      await vi.advanceTimersByTimeAsync(400);
      const started = turn().blocks[1];
      expect(turn().blocks[0]).toMatchObject({ streaming: false });
      expect(started).toMatchObject({ kind: "tools", calls: [{ running: true, output: "=== RUN   TestExpiry\n" }] });
      if (started?.kind !== "tools") throw new Error("expected a running tool");

      await vi.advanceTimersByTimeAsync(1000);
      expect(turn().blocks[1]).toMatchObject({
        id: started.id,
        calls: [{ id: started.calls[0]!.id, running: true, output: "=== RUN   TestExpiry\n--- PASS: TestExpiry\n" }],
      });

      await vi.advanceTimersByTimeAsync(500);
      expect(turn().blocks[1]).toMatchObject({ calls: [{ running: false, startedAt: NOW + 700, endedAt: NOW + 2200 }] });
      const openFence = turn().blocks[2];
      expect(openFence).toMatchObject({ kind: "text", text: "\x60\x60\x60go\n", streaming: true });
      await vi.advanceTimersByTimeAsync(1599);
      expect(turn().blocks[2]).toEqual(openFence);
      await vi.runAllTimersAsync();
      expect(turn()).toMatchObject({ state: "done", endedAt: NOW + 4000 });
      expect(turn().blocks[2]).toMatchObject({ id: openFence?.id, text: "\x60\x60\x60go\nconst timeout = 2\n\x60\x60\x60\n", streaming: false });
    } finally {
      t.dispose();
      vi.useRealTimers();
    }
  });

  it("does not apply scripted chunks to a new turn after interruption", async () => {
    vi.useFakeTimers();
    const t = scriptedTransport();
    try {
      t.subscribe(() => undefined);
      await vi.advanceTimersByTimeAsync(700);
      const interrupt = t.interrupt(streamSessionId);
      await vi.advanceTimersByTimeAsync(400);
      await interrupt;
      const send = t.send(streamSessionId, "Show the test summary.");
      await vi.advanceTimersByTimeAsync(150);
      await send;
      await vi.runAllTimersAsync();
      const [interrupted, next] = t.getSnapshot().details[streamSessionId]!.turns;
      expect(interrupted).toMatchObject({ state: "interrupted" });
      expect(interrupted?.blocks[1]).toMatchObject({ calls: [{ running: false, output: "=== RUN   TestExpiry\n" }] });
      expect(next).toMatchObject({ prompt: "Show the test summary.", state: "done" });
      expect(next?.blocks.filter((b) => b.kind === "text")).toEqual([
        expect.objectContaining({ text: expect.stringContaining("真的 agent 会在这里回答") }),
      ]);
      expect(next?.blocks.some((b) => b.kind === "tools")).toBe(false);
    } finally {
      t.dispose();
      vi.useRealTimers();
    }
  });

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

  it("transitions HOST_DOWN herdr env through starting to ready on startSession, and reverts with HostUnavailableError on problem", async () => {
    const ok = new FakeTransport(SCENARIOS["herdr-down"]);
    const seenStates: string[] = [];
    const unsub = ok.subscribe(() => {
      const env = ok.getSnapshot().envs.find((e) => e.machineId === "m-1" && e.envId === "herdr");
      if (env && seenStates.at(-1) !== env.hostState) seenStates.push(env.hostState);
    });
    try {
      const session = await ok.startSession({ machineId: "m-1", envId: "herdr", launcher: "claude-default", cwd: "/home/me/acme-api" });
      expect(session.id).toContain("m-1/herdr/");
      expect(seenStates).toEqual(["starting", "ready"]);
      expect(ok.getSnapshot().envs.find((e) => e.machineId === "m-1" && e.envId === "herdr")?.online).toBe(true);
    } finally {
      unsub();
      ok.dispose();
    }

    const fail = new FakeTransport(SCENARIOS["herdr-fail-start-failed"]);
    try {
      let caught: unknown;
      try {
        await fail.startSession({ machineId: "m-1", envId: "herdr", launcher: "claude-default", cwd: "/home/me/acme-api" });
      } catch (e) {
        caught = e;
      }
      expect(caught).toBeInstanceOf(HostUnavailableError);
      expect((caught as HostUnavailableError).message).toContain("herdr 没能启动");
      expect((caught as HostUnavailableError).detail).toContain("address already in use");
      expect(fail.getSnapshot().envs.find((e) => e.machineId === "m-1" && e.envId === "herdr")?.hostState).toBe("down");
    } finally {
      fail.dispose();
    }
  });

  it("browses grouped suggestions and typed paths, adds projects idempotently, and re-attaches live sessions", async () => {
    const t = new FakeTransport({
      title: "add-project",
      snapshot: () => {
        const snap = baseSnapshot();
        snap.sessions.push({
          id: "m-1/native/claude:solo-ui-kit",
          title: "整理按钮 tokens",
          project: "",
          machine: "my-mac",
          agent: "claude",
          role: "solo",
          attention: "quiet",
          cwd: "/home/me/work/ui-kit/packages/core",
          models: ["claude-sonnet-4-6"],
          model: "claude-sonnet-4-6",
          efforts: ["low", "medium", "high"],
          startedAt: NOW,
          updatedAt: NOW,
          busyDefault: "after_turn",
          caps: snap.sessions[0]!.caps,
          handoffs: [],
        });
        return snap;
      },
      fake: { instantFolders: true },
    });
    try {
      const suggestions = await t.browseFolders({ machineId: "m-1", envId: "native" });
      expect(suggestions.home).toBe("/home/me");
      expect(suggestions.folders.some((f) => f.source === "running" && f.agent === "codex")).toBe(true);
      expect(suggestions.folders.some((f) => f.source === "scan" && f.name === "ui-kit" && f.remote === "github.com/acme/ui-kit")).toBe(true);

      const children = await t.browseFolders({ machineId: "m-1", envId: "native", path: "~/work/" });
      expect(children.dir).toBe("/home/me/work");
      expect(children.folders.map((f) => f.name)).toEqual(["billing", "ui-kit"]);

      await expect(t.browseFolders({ machineId: "m-1", envId: "native", path: "/missing/dir" })).rejects.toThrow("找不到这个文件夹");
      await expect(t.browseFolders({ machineId: "m-1", envId: "native", path: "/etc/forbidden" })).rejects.toThrow("不允许访问");

      const added = await t.addProject({ machineId: "m-1", envId: "native", dir: "/home/me/work/ui-kit" });
      expect(added.id).toBe("dir:m-1:native:/home/me/work/ui-kit");
      expect(added.name).toBe("ui-kit");
      expect(added.remote).toBe("github.com/acme/ui-kit");
      expect(t.getSnapshot().projects.some((p) => p.id === added.id)).toBe(true);
      expect(t.getSnapshot().sessions.find((s) => s.id === "m-1/native/claude:solo-ui-kit")?.projectId).toBe(added.id);

      const again = await t.addProject({ machineId: "m-1", envId: "native", dir: "/home/me/work/ui-kit" });
      expect(again.id).toBe(added.id);
    } finally {
      t.dispose();
    }
  });

  it("removes a project, re-attributes sessions to deepest root or 其他会话, keeps data, and restores on re-add", async () => {
    const parentId = "dir:m-1:native:/home/me/work";
    const childDir = "/home/me/work/ui-kit";
    const childId = `dir:m-1:native:${childDir}`;
    const t = new FakeTransport({
      title: "remove-project",
      snapshot: () => {
        const snap = baseSnapshot();
        snap.projects.push(
          {
            id: parentId,
            name: "work",
            keys: [parentId],
            locations: [{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/work" }],
            machines: ["my-mac"],
            dirs: ["/home/me/work"],
            createdAt: NOW,
            rev: 1,
          },
          {
            id: childId,
            name: "ui-kit",
            keys: [childId],
            remote: "github.com/acme/ui-kit",
            locations: [{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: childDir }],
            machines: ["my-mac"],
            dirs: [childDir],
            createdAt: NOW,
            rev: 1,
          },
        );
        snap.sessions.push(
          {
            id: "m-1/native/claude:live-ui",
            title: "重构 Button",
            project: "ui-kit",
            projectId: childId,
            machine: "my-mac",
            agent: "claude",
            role: "leader",
            attention: "quiet",
            cwd: "/home/me/work/ui-kit/packages/core",
            models: ["claude-sonnet-4-6"],
            model: "claude-sonnet-4-6",
            efforts: ["low", "medium", "high"],
            startedAt: NOW,
            updatedAt: NOW,
            busyDefault: "after_turn",
            caps: snap.sessions[0]!.caps,
            handoffs: [],
          },
          {
            id: "m-1/native/codex:ended-ui",
            title: "旧任务",
            project: "ui-kit",
            projectId: childId,
            machine: "my-mac",
            agent: "codex",
            role: "leader",
            attention: "quiet",
            ended: true,
            cwd: childDir,
            models: ["gpt-5"],
            model: "gpt-5",
            efforts: ["medium"],
            startedAt: NOW - 10_000,
            updatedAt: NOW - 5_000,
            busyDefault: "after_turn",
            caps: snap.sessions[0]!.caps,
            handoffs: [],
          },
        );
        snap.tasks.push({
          id: "t-ui-keep",
          projectId: childId,
          goal: "保留的任务",
          state: "working",
          leaderSessionId: "m-1/native/claude:live-ui",
          dir: childDir,
          acceptance: { criteria: [], tools: [], evidence: [] },
          createdAt: NOW,
          updatedAt: NOW,
          rev: 1,
        });
        snap.ledgers[childId] = {
          entries: [{ id: "le-ui-1", projectId: childId, at: NOW, source: "user", text: "保留的流水" }],
          moreBefore: false,
          notes: [],
          loaded: true,
        };
        return snap;
      },
      fake: { instantFolders: true },
    });

    try {
      // Remove child -> sessions re-attribute to parent work root; tasks & ledger remain under archived id.
      await t.removeProject(childId);
      expect(t.getSnapshot().projects.some((p) => p.id === childId)).toBe(false);
      expect(t.getSnapshot().sessions.find((s) => s.id === "m-1/native/claude:live-ui")?.projectId).toBe(parentId);
      expect(t.getSnapshot().sessions.find((s) => s.id === "m-1/native/codex:ended-ui")?.projectId).toBe(parentId);
      expect(t.getSnapshot().tasks.some((task) => task.id === "t-ui-keep" && task.projectId === childId)).toBe(true);
      expect(t.getSnapshot().ledgers[childId]?.entries[0]?.text).toBe("保留的流水");

      // Removing a missing project throws not_found copy.
      await expect(t.removeProject(childId)).rejects.toThrow("找不到这个项目");

      // Remove parent too -> sessions fall back to ungrouped (独行).
      await t.removeProject(parentId);
      expect(t.getSnapshot().sessions.find((s) => s.id === "m-1/native/claude:live-ui")?.projectId).toBeUndefined();
      expect(t.getSnapshot().sessions.find((s) => s.id === "m-1/native/claude:live-ui")?.project).toBe("");
      expect(t.getSnapshot().sessions.find((s) => s.id === "m-1/native/codex:ended-ui")?.projectId).toBeUndefined();

      // Re-add child folder -> restores archived project id & re-attaches both live and ended sessions.
      const restored = await t.addProject({ machineId: "m-1", envId: "native", dir: childDir });
      expect(restored.id).toBe(childId);
      expect(restored.rev).toBe(2);
      expect(t.getSnapshot().sessions.find((s) => s.id === "m-1/native/claude:live-ui")?.projectId).toBe(childId);
      expect(t.getSnapshot().sessions.find((s) => s.id === "m-1/native/codex:ended-ui")?.projectId).toBe(childId);
      expect(t.getSnapshot().ledgers[childId]?.entries[0]?.text).toBe("保留的流水");
    } finally {
      t.dispose();
    }
  });

  it("simulates send delivery outcomes, retryOutcome, clientMsgId on turns, and terminalSessionIds", async () => {
    const t = new FakeTransport({
      title: "delivery",
      snapshot: () => {
        const snap = baseSnapshot();
        const s = snap.sessions.find((x) => x.id === "claude:l-login")!;
        s.attention = "quiet";
        return snap;
      },
      fake: {
        sendOutcome: "not_submitted",
        retryOutcome: "yes",
        terminalSessionIds: ["codex:w-login-1"],
      },
    });
    try {
      expect(t.terminalAccess("codex:w-login-1").mirror).toBe(true);
      await expect(t.send("claude:l-login", "hello", undefined, "cid-1")).rejects.toBeInstanceOf(SendUnconfirmedError);
      await t.send("claude:l-login", "hello", undefined, "cid-2", [], { retryOf: "cid-1" });
      const lastTurn = t.getSnapshot().details["claude:l-login"]?.turns.at(-1);
      expect(lastTurn).toMatchObject({ prompt: "hello", clientMsgId: "cid-2" });
    } finally {
      t.dispose();
    }
  });
});
