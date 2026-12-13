import { describe, expect, it } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { CAPS } from "@/dev/fixtures/caps";
import { taskOfSession } from "@/model/selectors";
import type { HubSnapshot, SessionDetail, SessionView, TaskView } from "@/model/types";

import {
  buildDesktopModel,
  desktopTaskCapabilities,
  leaderWaitingForWorkers,
  sortTasksForWelcome,
} from "./taskModel";

const NOW = Date.UTC(2026, 11, 13, 14, 30, 0);

function makeSession(overrides: Partial<SessionView> & { id: string; role: SessionView["role"] }): SessionView {
  return {
    title: overrides.id,
    project: "acme-api",
    projectId: "proj-acme",
    machine: "my-mac",
    machineId: "m1",
    envId: "native",
    agent: "claude",
    model: "Opus 5.5",
    effort: "high",
    models: ["Opus 5.5", "Sonnet 5.5"],
    efforts: ["low", "medium", "high"],
    attention: "quiet",
    startedAt: NOW - 600_000,
    updatedAt: NOW - 60_000,
    busyDefault: "after_turn",
    caps: CAPS.claude,
    ...overrides,
  };
}

function makeTask(overrides: Partial<TaskView> & { id: string; leaderSessionId: string }): TaskView {
  return {
    projectId: "proj-acme",
    goal: "重构 auth 会话层",
    state: "working",
    dir: "/work/acme-api",
    acceptance: { criteria: [], tools: [], evidence: [] },
    createdAt: NOW - 600_000,
    updatedAt: NOW - 30_000,
    rev: 1,
    ...overrides,
  };
}

function makeHub(overrides: Partial<HubSnapshot> = {}): HubSnapshot {
  return {
    hub: {
      name: "Firelink",
      connected: true,
      role: "owner",
      canEditPersonas: true,
      caps: {
        ledger: true,
        teams: true,
        runtime: true,
        terminal: true,
        plugins: false,
        hubPlugins: false,
        trouble: true,
        headlessMove: false,
        userLeaders: true,
        userWorkers: true,
        taskGroups: true,
      },
    },
    machines: [{ id: "m1", name: "my-mac", online: true, build: 100, latestBuild: 100, behind: false, updatesItself: false, canUpdate: false, setupProblems: 0 }],
    envs: [{ machineId: "m1", machineName: "my-mac", envId: "native", name: "native", online: true, hostKind: "runtime", hostState: "ready", launchable: true, caps: ["worktrees"] }],
    projects: [
      {
        id: "proj-acme",
        name: "acme-api",
        keys: ["acme-api"],
        locations: [{ machineId: "m1", machineName: "my-mac", envId: "native", dir: "/work/acme-api" }],
        machines: ["my-mac"],
        dirs: ["/work/acme-api"],
        pinned: false,
        createdAt: NOW - 3_600_000,
        rev: 1,
      },
    ],
    ledgers: {},
    boards: [],
    plugins: {},
    tasks: [],
    sessions: [],
    details: {},
    personas: {},
    now: NOW,
    ...overrides,
  };
}

describe("layoutI taskModel desktop adapter", () => {
  it("orders active and quiet sections independently without hiding pending Workers or completed tasks", () => {
    const hub = makeHub();
    const project = hub.projects[0]!;
    hub.projects = ["empty", "idle", "busy", "closed", "pending", "unread"].map((id) => ({
      ...project, id, name: id, pinned: id === "empty" || id === "busy",
    }));
    hub.sessions = [
      makeSession({ id: "k1", role: "keeper", projectId: "idle", updatedAt: NOW - 50 }),
      makeSession({ id: "k2", role: "keeper", projectId: "busy", attention: "working", updatedAt: NOW - 70 }),
      makeSession({ id: "k3", role: "keeper", projectId: "unread", attention: "new", updatedAt: NOW - 60 }),
      makeSession({ id: "leader", role: "leader", projectId: "closed", doneAt: NOW - 10, updatedAt: NOW - 10 }),
      makeSession({ id: "worker", role: "worker", projectId: "pending", attention: "waiting", updatedAt: NOW - 30 }),
    ];
    const model = buildDesktopModel(hub, "m1");
    const local = model.localMachine!;
    expect(local.projects.map((p) => p.key)).toEqual(["pending", "unread", "busy"]);
    expect(local.quietProjects.map((p) => p.key)).toEqual(["closed", "idle", "empty"]);
    expect(local.quietProjects[0]?.doneTasks.map((t) => t.id)).toEqual(["session:leader"]);
    expect(model.projects).toHaveLength(6);
    expect(model.needs.map((n) => n.projectKey)).toEqual(["pending"]);
  });

  it("hydrates multi-leader tasks onto desktop project groups with session lookup and diff totals", () => {
    const leader1 = makeSession({
      id: "m1/native/claude:l1",
      role: "leader",
      title: "方案和实现",
      taskId: "t-auth",
      userDriven: true,
      waitingForWorkers: true,
      worktree: { branch: "wt/auth-token", dir: "/work/acme-api-wt", state: "active" },
    });
    const leader2 = makeSession({
      id: "m1/native/codex:l2",
      role: "leader",
      agent: "codex",
      model: "GPT-6.3",
      title: "审每个 diff",
      taskId: "t-auth",
      userDriven: true,
      startedAt: NOW - 500_000,
    });
    const wAsk = makeSession({
      id: "m1/native/codex:w-ask",
      role: "worker",
      parentId: leader1.id,
      taskId: "t-auth",
      title: "写迁移脚本",
      attention: "waiting",
    });
    const wRun = makeSession({
      id: "m1/native/claude:w-run",
      role: "worker",
      parentId: leader2.id,
      taskId: "t-auth",
      title: "跑 auth 测试",
      attention: "working",
      activity: "运行 go test ./internal/auth/...",
      turnStartedAt: NOW - 41_000,
    });
    const wStopped = makeSession({
      id: "m1/native/claude:w-stop",
      role: "worker",
      parentId: leader1.id,
      taskId: "t-auth",
      title: "修 lint",
      attention: "quiet",
    });
    const wDone = makeSession({
      id: "m1/native/claude:w-done",
      role: "worker",
      parentId: leader1.id,
      taskId: "t-auth",
      title: "改 token 签发",
      ended: true,
      finishedAt: NOW - 120_000,
      attention: "archived",
    });

    const details: Record<string, SessionDetail> = {
      [wAsk.id]: {
        turns: [
          {
            id: "t1",
            cause: "you",
            prompt: "",
            startedAt: NOW - 72_000,
            state: "running",
            blocks: [
              {
                kind: "interaction",
                id: "b1",
                interaction: {
                  kind: "permission",
                  id: "perm-1",
                  tool: "shell",
                  summary: 'psql "$DB" -c "DROP TABLE sessions_legacy"',
                  scopes: ["once"],
                  destructive: true,
                  destructiveReason: "会删除表 sessions_legacy",
                  state: "pending",
                },
              },
            ],
          },
        ],
        suggestions: [],
        queued: [],
        background: [],
      },
      [wStopped.id]: {
        turns: [{ id: "ts1", cause: "you", prompt: "", startedAt: NOW - 50_000, state: "interrupted", blocks: [] }],
        suggestions: [],
        queued: [],
        background: [],
      },
    };

    const task = makeTask({
      id: "t-auth",
      leaderSessionId: leader1.id,
      leaderSessionIds: [leader1.id, leader2.id],
      branch: "wt/auth-token",
      edits: [
        { path: "internal/auth/token.go", added: 41, removed: 6 },
        { path: "internal/auth/middleware.go", added: 18, removed: 11 },
      ],
    });
    const hub = makeHub({
      tasks: [task],
      sessions: [leader1, leader2, wDone, wAsk, wRun, wStopped],
      details,
    });

    expect(taskOfSession(hub, leader2)?.id).toBe("t-auth");

    const model = buildDesktopModel(hub, "m1");
    expect(model.localMachine?.projects).toHaveLength(1);
    const project = model.localMachine!.projects[0]!;
    expect(project.needCount).toBe(1);
    expect(project.activeTasks).toHaveLength(1);
    const item = project.activeTasks[0]!;
    expect(item.leaders.map((l) => l.id)).toEqual([leader1.id, leader2.id]);
    expect(item.workers.map((w) => w.id)).toEqual([wAsk.id, wRun.id, wStopped.id, wDone.id]);
    expect(item.counts).toEqual({ total: 4, live: 2, error: 0, needs: 1, working: 1, stopped: 1, done: 1 });
    expect(item.diff).toEqual({ added: 59, removed: 17 });
    expect(model.taskBySessionId.get(wRun.id)?.id).toBe("t-auth");
    expect(model.needs[0]?.projectKey).toBe(project.key);
  });

  it("ranks open-transcript worker errors above needs and reflects optimistic finish on project groups", () => {
    const keeper = makeSession({ id: "m1/native/claude:keeper", role: "keeper", title: "Keeper" });
    const lErr = makeSession({ id: "m1/native/claude:err", role: "leader", title: "出错任务", updatedAt: NOW - 500 });
    const lAudit = makeSession({
      id: "m1/native/codex:audit",
      role: "leader",
      parentId: keeper.id,
      taskId: "t-audit",
      title: "补审计日志",
      attention: "waiting",
      updatedAt: NOW - 400,
    });
    const wErr = makeSession({ id: "m1/native/claude:werr", role: "worker", parentId: lErr.id, title: "修 lint" });
    const task = makeTask({ id: "t-audit", goal: "补审计日志", leaderSessionId: lAudit.id, leaderSessionIds: [lAudit.id] });
    const hub = makeHub({
      tasks: [task],
      sessions: [keeper, lErr, lAudit, wErr],
      details: {
        [wErr.id]: {
          turns: [{ id: "e1", cause: "you", prompt: "", startedAt: NOW - 10_000, state: "done", blocks: [{ kind: "notice", id: "n1", tone: "error", text: "exit status 1" }] }],
          suggestions: [],
          queued: [],
          background: [],
        },
      },
    });

    const before = buildDesktopModel(hub, "m1");
    expect(sortTasksForWelcome(before.tasks).map((t) => [t.title, t.state])).toEqual([
      ["出错任务", "error"],
      ["补审计日志", "needs"],
    ]);
    expect(leaderWaitingForWorkers(hub, { ...lErr, waitingForWorkers: true })).toBe(true);

    const duringUndo = buildDesktopModel(hub, "m1", { finishingTaskIds: new Set(["t-audit"]) });
    expect(duringUndo.projects[0]?.activeTasks).toHaveLength(1);
    expect(duringUndo.projects[0]?.doneTasks).toHaveLength(1);
    expect(duringUndo.projects[0]?.needCount).toBe(0);
  });

  it("gates task actions cleanly on legacy hubs without taskGroups or userWorkers", () => {
    const legacyHub = makeHub({
      hub: {
        name: "OldHub",
        connected: true,
        role: "owner",
        canEditPersonas: true,
        caps: { ledger: true, teams: true, runtime: true, terminal: false, plugins: false, hubPlugins: false, trouble: false, headlessMove: false, userLeaders: true, userWorkers: false, taskGroups: false },
      },
      sessions: [makeSession({ id: "m1/native/claude:solo-leader", role: "leader", title: "旧版 Leader" })],
    });

    expect(desktopTaskCapabilities(legacyHub)).toEqual({
      canTaskGroups: false,
      canUserLeaders: true,
      canUserWorkers: false,
      canFinish: false,
      canAddLeader: false,
      canAddWorker: false,
    });
    const model = buildDesktopModel(legacyHub, "m1");
    expect(model.tasks).toHaveLength(1);
    expect(model.tasks[0]?.id).toBe("session:m1/native/claude:solo-leader");
  });

  it("supports startLeader(taskId), startWorker, and preflight/confirmed finish in FakeTransport", async () => {
    const transport = new FakeTransport({
      title: "task model test",
      snapshot: () => makeHub(),
      fake: { instantLaunchers: true },
    });
    const l1 = await transport.startLeader({
      machineId: "m1",
      envId: "native",
      launcher: "claude-default",
      cwd: "/work/acme-api",
      projectId: "proj-acme",
      prompt: "重构认证层",
    });
    expect(l1.taskId).toBeTruthy();

    const l2 = await transport.startLeader({
      machineId: "m1",
      envId: "native",
      launcher: "codex-default",
      cwd: "/work/acme-api",
      projectId: "proj-acme",
      taskId: l1.taskId,
      prompt: "审每个 diff",
    });
    expect(l2.taskId).toBe(l1.taskId);

    const w1 = await transport.startWorker({
      parentId: l1.id,
      launcher: "pi-default",
      prompt: "补单元测试",
    });
    expect(w1.role).toBe("worker");
    expect(w1.agent).toBe("pi");
    expect(w1.parentId).toBe(l1.id);
    expect(w1.taskId).toBe(l1.taskId);

    const running = await transport.finish({ taskId: l1.taskId!, requestId: "req-check" });
    expect(running).toContain(l1.id);
    expect(running).toContain(w1.id);
    expect(buildDesktopModel(transport.getSnapshot(), "m1").tasks).toHaveLength(1);

    expect(await transport.finish({ taskId: l1.taskId!, requestId: "req-check" })).toEqual(running);

    const after = await transport.finish({ taskId: l1.taskId!, requestId: "req-confirm", confirm: true });
    expect(after).toEqual([]);
    const model = buildDesktopModel(transport.getSnapshot(), "m1");
    expect(model.tasks).toHaveLength(0);
    expect(model.doneTasks).toHaveLength(1);
    transport.dispose();
  });
});
