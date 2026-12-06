import { describe, expect, it } from "vitest";

import type { EnvView, LedgerNote, TaskView } from "@/model/types";

import {
  eligibleFireKeeperEnvs,
  fireKeeperSwapLaunchers,
  formatLocation,
  groupNotes,
  ledgerTime,
  partitionTasks,
  pickDefaultLauncher,
  resolveNoteConflict,
  shortCommit,
  taskAcceptanceSummary,
} from "./projectState";

const NOW = new Date(2026, 10, 24, 14, 30).getTime();

const makeTask = (id: string, state: TaskView["state"], updatedAt: number): TaskView => ({
  id,
  projectId: "p1",
  goal: id,
  state,
  leaderSessionId: "m1/native/claude:l",
  dir: "/home/me/app",
  acceptance: { criteria: [], tools: [], evidence: [] },
  createdAt: 1,
  updatedAt,
  rev: 1,
});

describe("projectState helpers", () => {
  it("formats native and non-native project locations and 24h ledger timestamps", () => {
    expect(formatLocation({ machineId: "m1", machineName: "my-mac", envId: "native", dir: "/home/me/app" })).toBe("my-mac · /home/me/app");
    expect(formatLocation({ machineId: "m2", machineName: "dev-box", envId: "wsl:Ubuntu", dir: "/home/me/app" })).toBe("dev-box · wsl:Ubuntu · /home/me/app");
    expect(ledgerTime(new Date(2026, 10, 24, 9, 5).getTime(), NOW)).toBe("09:05");
    expect(ledgerTime(new Date(2026, 10, 23, 18, 42).getTime(), NOW)).toBe("11/23 18:42");
    expect(shortCommit("a1b2c3d4e5f67890")).toBe("a1b2c3d");
  });

  it("groups notes in fixed kind order, omits empty groups, and puts unreviewed first", () => {
    const notes: LedgerNote[] = [
      { id: "n1", projectId: "p1", kind: "pitfall", title: "old", body: "", reviewed: true, updatedAt: 500, rev: 1 },
      { id: "n2", projectId: "p1", kind: "decision", title: "reviewed", body: "", reviewed: true, updatedAt: 900, rev: 2 },
      { id: "n3", projectId: "p1", kind: "decision", title: "pending", body: "", reviewed: false, updatedAt: 100, rev: 1 },
    ];
    const grouped = groupNotes(notes);
    expect(grouped.map((g) => `${g.kind}:${g.label}`)).toEqual(["decision:决定", "pitfall:踩坑"]);
    expect(grouped[0]?.notes.map((n) => n.id)).toEqual(["n3", "n2"]);
  });

  it("partitions tasks in interrupted -> waiting -> review -> working -> planning order and folds done/failed", () => {
    const { active, ended } = partitionTasks([
      makeTask("plan", "planning", 900),
      makeTask("done", "done", 800),
      makeTask("work", "working", 700),
      makeTask("wait", "waiting", 100),
      makeTask("rev", "review", 200),
      makeTask("intr", "interrupted", 50),
      makeTask("fail", "failed", 950),
    ]);
    expect(active.map((t) => t.id)).toEqual(["intr", "wait", "rev", "work", "plan"]);
    expect(ended.map((t) => t.id)).toEqual(["fail", "done"]);
  });

  it("summarizes task acceptance criteria and unreviewed evidence", () => {
    const task: TaskView = {
      id: "t1",
      projectId: "p1",
      goal: "Ship",
      state: "review",
      leaderSessionId: "m1/native/claude:l",
      dir: "/home/me/app",
      acceptance: {
        criteria: [{ text: "a", met: true }, { text: "b", met: false }],
        tools: ["go test"],
        evidence: [
          { blobId: "0123456789abcdef0123456789abcdef", attachment: { id: "1", name: "a.png", mime: "image/png" }, kind: "screenshot", note: "ok", reviewed: false },
          { blobId: "fedcba9876543210fedcba9876543210", attachment: { id: "2", name: "b.txt", mime: "text/plain" }, kind: "report", note: "log", reviewed: true },
        ],
      },
      createdAt: 1,
      updatedAt: 2,
      rev: 1,
    };
    expect(taskAcceptanceSummary(task)).toBe("验收 1/2 · 2 份证据 · 1 份未看");
  });

  it("resolves note version conflict as updated server copy or deleted", () => {
    const server: LedgerNote = { id: "n1", projectId: "p1", kind: "decision", title: "Server", body: "New", reviewed: true, updatedAt: 99, rev: 4 };
    expect(resolveNoteConflict("n1", [server])).toEqual({ kind: "updated", server });
    expect(resolveNoteConflict("n1", [])).toEqual({ kind: "deleted" });
  });

  it("filters local online runtime envs for Fire Keeper and defaults launcher to Claude", () => {
    const envs: EnvView[] = [
      { machineId: "m1", machineName: "my-mac", envId: "native", name: "native", online: true, hostState: "ready", launchable: true, hostKind: "herdr", caps: [] },
      { machineId: "m1", machineName: "my-mac", envId: "herdr-down", name: "herdr-down", online: false, hostState: "down", launchable: true, hostKind: "herdr", caps: [] },
      { machineId: "m1", machineName: "my-mac", envId: "runtime", name: "runtime", online: true, hostState: "ready", launchable: true, hostKind: "runtime", caps: [] },
      { machineId: "m2", machineName: "remote", envId: "runtime", name: "runtime", online: true, hostState: "ready", launchable: true, hostKind: "runtime", chained: true, caps: [] },
      { machineId: "m3", machineName: "off", envId: "runtime", name: "runtime", online: false, hostState: "down", launchable: false, hostKind: "runtime", caps: [] },
    ];
    expect(eligibleFireKeeperEnvs(envs).map((e) => `${e.machineId}/${e.envId}`)).toEqual(["m1/runtime"]);
    expect(pickDefaultLauncher([{ name: "codex-default", agent: "codex" }, { name: "claude-main", agent: "claude" }])).toBe("claude-main");
    expect(pickDefaultLauncher([{ name: "codex-default", agent: "codex" }])).toBe("codex-default");
  });

  it("prefers another agent and excludes the current launch configuration at the same place", () => {
    const launchers = [
      { name: "agy", agent: "agy" }, { name: "agy-other", agent: "agy" }, { name: "claude", agent: "claude" },
    ];
    expect(fireKeeperSwapLaunchers(launchers, "agy", "agy", true).map((l) => l.name)).toEqual(["claude", "agy-other"]);
    expect(fireKeeperSwapLaunchers(launchers, "agy", "agy", false).map((l) => l.name)).toEqual(["claude", "agy", "agy-other"]);
  });
});
