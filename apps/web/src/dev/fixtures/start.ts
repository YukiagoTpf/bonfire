import type { LauncherOption, ModelOption } from "@/model/transport";
import type { HubSnapshot } from "@/model/types";

import { baseSnapshot, minutesAgo } from "./base";
import { BUSY_DEFAULT, CAPS, MODELS } from "./caps";
import type { Scenario } from "./scenarios";

export const START_LAUNCHERS: LauncherOption[] = [
  { name: "claude-code", agent: "claude", description: "Claude Code" },
  { name: "codex", agent: "codex", description: "Codex" },
  { name: "agy", agent: "agy", description: "Antigravity" },
];

export const START_MODELS: Record<string, ModelOption[]> = {
  "claude-code": [
    { value: "claude-opus-5-5", description: "200k", current: true, efforts: ["low", "medium", "high", "xhigh", "max"], supportsImage: true },
    { value: "claude-sonnet-5-5", description: "200k", efforts: ["low", "medium", "high", "xhigh"], supportsImage: true },
    { value: "claude-haiku-5-5", description: "200k", efforts: ["low", "medium", "high"], supportsImage: true },
  ],
  codex: [
    { value: "gpt-5.5", description: "256k", current: true, efforts: ["low", "medium", "high"], supportsImage: true },
    { value: "gpt-5.5-mini", description: "128k", efforts: ["low", "medium", "high"], supportsImage: true },
  ],
  agy: [
    { value: "gemini-3-pro", description: "1M", current: true, efforts: ["low", "medium", "high"], supportsImage: true },
    { value: "gemini-3-flash", description: "1M", efforts: ["low", "medium", "high"], supportsImage: true },
  ],
};

const RUNTIME_AGENT_PERMISSIONS: Record<string, string[]> = {
  claude: ["default", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"],
  codex: ["on-request:workspace-write", "on-request:workspace-write:auto_review", "on-request:read-only"],
  agy: ["default", "accept-edits", "auto", "plan"],
};

export const START_STARTING_LEADER_ID = "m-2/runtime/claude:l-coupon";
export const WORKTREE_ASK_SESSION_ID = "m-2/runtime/claude:l-wt-ask";

/**
 * Shared fixture snapshot for the start page (开始页):
 * - Machines: `my-mac` (local), `build-box` (Linux), `my-pc · WSL`
 * - Projects:
 *   - `acme-api` (git, main; has running Leader 「修登录超时」 in main checkout)
 *   - `web-shop` (git, main)
 *   - `notes` (not git)
 *   - `game-client` (big git repo on `my-pc · WSL`, worktree remembered OFF)
 */
export function startBaseSnapshot(): HubSnapshot {
  const snap = baseSnapshot();
  snap.hub.role = "owner";
  snap.hub.caps = {
    ...snap.hub.caps,
    ledger: true,
    teams: true,
    runtime: true,
    addProject: true,
    removeProject: true,
    userLeaders: true,
  };

  snap.machines = [
    {
      id: "m-1",
      name: "my-mac",
      online: true,
      build: 103,
      latestBuild: 103,
      updatesItself: true,
      behind: false,
      canUpdate: false,
      setupProblems: 0,
    },
    {
      id: "m-2",
      name: "build-box",
      online: true,
      build: 103,
      latestBuild: 103,
      updatesItself: true,
      behind: false,
      canUpdate: false,
      setupProblems: 0,
    },
    {
      id: "m-3",
      name: "my-pc",
      online: true,
      build: 103,
      latestBuild: 103,
      updatesItself: true,
      behind: false,
      canUpdate: false,
      setupProblems: 0,
    },
  ];

  snap.envs = [
    {
      machineId: "m-1",
      machineName: "my-mac",
      envId: "runtime",
      name: "runtime",
      online: true,
      hostState: "ready",
      launchable: true,
      hostKind: "runtime",
      caps: ["ledger", "folders", "worktrees"],
      agentPermissionModes: RUNTIME_AGENT_PERMISSIONS,
    },
    {
      machineId: "m-1",
      machineName: "my-mac",
      envId: "native",
      name: "native",
      online: true,
      hostState: "ready",
      launchable: true,
      hostKind: "herdr",
      caps: ["ledger", "folders"],
    },
    {
      machineId: "m-2",
      machineName: "build-box",
      envId: "runtime",
      name: "runtime",
      online: true,
      hostState: "ready",
      launchable: true,
      hostKind: "runtime",
      caps: ["ledger", "folders", "worktrees"],
      agentPermissionModes: RUNTIME_AGENT_PERMISSIONS,
    },
    {
      machineId: "m-3",
      machineName: "my-pc",
      envId: "wsl:Ubuntu:runtime",
      name: "WSL Ubuntu",
      online: true,
      hostState: "ready",
      launchable: true,
      hostKind: "runtime",
      caps: ["ledger", "folders", "worktrees"],
      agentPermissionModes: RUNTIME_AGENT_PERMISSIONS,
    },
  ];

  snap.projects = [
    {
      id: "acme-api",
      name: "acme-api",
      keys: ["dir:m-1:native:/home/me/acme-api"],
      remote: "github.com/acme/acme-api",
      locations: [{ machineId: "m-1", machineName: "my-mac", envId: "runtime", dir: "/home/me/acme-api" }],
      machines: ["my-mac"],
      dirs: ["/home/me/acme-api"],
      git: true,
      branch: "main",
      createdAt: minutesAgo(60 * 24 * 10),
      pinned: true,
      rev: 1,
    },
    {
      id: "web-shop",
      name: "web-shop",
      keys: ["dir:m-2:native:/home/me/web-shop"],
      remote: "github.com/acme/web-shop",
      locations: [{ machineId: "m-2", machineName: "build-box", envId: "runtime", dir: "/home/me/web-shop" }],
      machines: ["build-box"],
      dirs: ["/home/me/web-shop"],
      git: true,
      branch: "main",
      createdAt: minutesAgo(60 * 24 * 6),
      rev: 1,
    },
    {
      id: "notes",
      name: "notes",
      keys: ["dir:m-1:native:/home/me/notes"],
      locations: [{ machineId: "m-1", machineName: "my-mac", envId: "runtime", dir: "/home/me/notes" }],
      machines: ["my-mac"],
      dirs: ["/home/me/notes"],
      git: false,
      createdAt: minutesAgo(60 * 24 * 3),
      rev: 1,
    },
    {
      id: "game-client",
      name: "game-client",
      keys: ["dir:m-3:wsl:Ubuntu:/home/me/game-client"],
      remote: "github.com/acme/game-client",
      locations: [{ machineId: "m-3", machineName: "my-pc", envId: "wsl:Ubuntu:runtime", dir: "/home/me/game-client" }],
      machines: ["my-pc"],
      dirs: ["/home/me/game-client"],
      git: true,
      branch: "main",
      defaultWorktreeOff: true,
      createdAt: minutesAgo(60 * 24 * 14),
      rev: 1,
    },
  ];

  // Keep acme-api on my-mac (with its running Leader in main checkout) and web-shop on build-box.
  for (const s of snap.sessions) {
    if (s.projectId === "acme-api" || s.project === "acme-api") {
      s.machine = "my-mac";
      s.machineId = "m-1";
      s.envId = "runtime";
    } else if (s.machine === "dev-box" || s.projectId === "web-shop" || s.project === "web-shop") {
      s.machine = "build-box";
      s.machineId = "m-2";
      s.envId = "runtime";
    } else if (s.machine === "my-mac") {
      s.machineId = "m-1";
      s.envId = "runtime";
    }
    if (s.id === "claude:l-login") {
      s.cwd = "/home/me/acme-api";
    }
  }

  return snap;
}

export const START_SCENARIO: Scenario = {
  title: "开始页",
  snapshot: startBaseSnapshot,
  fake: {
    instantLaunchers: true,
    instantFolders: true,
    launchers: START_LAUNCHERS,
    takesFiles: true,
    startModels: START_MODELS,
  },
};

export const START_STARTING_SCENARIO: Scenario = {
  title: "开始页：正在建 worktree 并启动 Leader（中文回退分支名）",
  snapshot() {
    const snap = startBaseSnapshot();
    const prompt = "给结账页加上优惠券输入和校验，支持满减和过期提示";
    const keeper = snap.sessions.find((s) => s.role === "keeper" && s.projectId === "web-shop" && !s.ended);
    snap.sessions.push({
      id: START_STARTING_LEADER_ID,
      title: "给结账页加上优惠券输入和校验",
      project: "web-shop",
      projectId: "web-shop",
      machine: "build-box",
      machineId: "m-2",
      envId: "runtime",
      cwd: "/home/me/web-shop/.bonfire/worktrees/leader-1124-9c4e",
      agent: "claude",
      launcher: "claude-code",
      model: "claude-opus-5-5",
      effort: "high",
      permissionMode: "acceptEdits",
      models: MODELS.claude.models,
      efforts: MODELS.claude.efforts,
      role: "leader",
      userDriven: true,
      parentId: keeper?.id,
      attention: "working",
      starting: true,
      worktree: {
        branch: "leader-1124-9c4e",
        base: "main",
        dir: "/home/me/web-shop/.bonfire/worktrees/leader-1124-9c4e",
        repoRoot: "/home/me/web-shop",
        state: "active",
      },
      activity: "正在建 worktree…",
      startedAt: snap.now,
      turnStartedAt: snap.now,
      updatedAt: snap.now,
      busyDefault: BUSY_DEFAULT,
      caps: CAPS.claude,
      context: { used: 0, window: 200_000 },
    });
    snap.details[START_STARTING_LEADER_ID] = {
      turns: [
        {
          id: "turn-starting-1",
          cause: "you",
          prompt,
          startedAt: snap.now,
          state: "running",
          blocks: [],
        },
      ],
      queued: [],
      background: [],
    };
    return snap;
  },
  fake: {
    instantLaunchers: true,
    instantFolders: true,
    launchers: START_LAUNCHERS,
    takesFiles: true,
    startModels: START_MODELS,
  },
};

export const WORKTREE_ASK_SCENARIO: Scenario = {
  title: "会话结束：worktree 留着还是删掉",
  snapshot() {
    const snap = startBaseSnapshot();
    const keeper = snap.sessions.find((s) => s.role === "keeper" && s.projectId === "web-shop" && !s.ended);
    snap.sessions.push({
      id: WORKTREE_ASK_SESSION_ID,
      title: "Fix checkout coupon validation",
      project: "web-shop",
      projectId: "web-shop",
      machine: "build-box",
      machineId: "m-2",
      envId: "runtime",
      cwd: "/home/me/web-shop/.bonfire/worktrees/fix-checkout-coupon",
      agent: "claude",
      launcher: "claude-code",
      model: "claude-opus-5-5",
      effort: "high",
      permissionMode: "acceptEdits",
      models: MODELS.claude.models,
      efforts: MODELS.claude.efforts,
      role: "leader",
      userDriven: true,
      parentId: keeper?.id,
      attention: "waiting",
      ended: true,
      brief: {
        goal: "Fix checkout coupon validation",
        now: "已完成校验逻辑和单元测试，等决定 worktree 去留",
        outcome: "改了 4 个文件，38 个测试全过",
      },
      worktree: {
        branch: "fix-checkout-coupon",
        base: "main",
        dir: "/home/me/web-shop/.bonfire/worktrees/fix-checkout-coupon",
        repoRoot: "/home/me/web-shop",
        state: "ask",
      },
      startedAt: minutesAgo(35),
      updatedAt: minutesAgo(2),
      busyDefault: BUSY_DEFAULT,
      caps: CAPS.claude,
      editedFiles: 4,
      linesAdded: 86,
      linesRemoved: 14,
      context: { used: 42_000, window: 200_000 },
    });
    snap.tasks.push({
      id: "task-wt-ask",
      projectId: "web-shop",
      goal: "Fix checkout coupon validation",
      state: "done",
      leaderSessionId: WORKTREE_ASK_SESSION_ID,
      dir: "/home/me/web-shop/.bonfire/worktrees/fix-checkout-coupon",
      branch: "fix-checkout-coupon",
      acceptance: { criteria: [], tools: [], evidence: [] },
      createdAt: minutesAgo(35),
      updatedAt: minutesAgo(2),
      rev: 1,
    });
    snap.details[WORKTREE_ASK_SESSION_ID] = {
      turns: [
        {
          id: "turn-wt-ask-1",
          cause: "you",
          prompt: "Fix checkout coupon validation and expiry check",
          digest: "Fix checkout coupon validation → 改了 4 个文件，38 个测试全过",
          startedAt: minutesAgo(35),
          endedAt: minutesAgo(2),
          state: "done",
          blocks: [
            {
              kind: "text",
              id: "wt-ask-reply",
              text: "已补上优惠券格式校验和过期时间检查，相关 38 个单元测试全部通过。改动留在当前 worktree 分支 `fix-checkout-coupon` 上。",
            },
          ],
        },
      ],
      queued: [],
      background: [],
    };
    return snap;
  },
  fake: {
    instantLaunchers: true,
    instantFolders: true,
    launchers: START_LAUNCHERS,
    takesFiles: true,
    startModels: START_MODELS,
    worktreeDelete: {
      [WORKTREE_ASK_SESSION_ID]: { uncommittedFiles: 3, unmergedCommits: 2, branchKept: false },
    },
  },
};
