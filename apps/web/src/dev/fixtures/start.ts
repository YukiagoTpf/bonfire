import type { LauncherOption } from "@/model/transport";
import type { HubSnapshot } from "@/model/types";

import { baseSnapshot, minutesAgo } from "./base";
import { BUSY_DEFAULT, CAPS, MODELS } from "./caps";
import type { Scenario } from "./scenarios";

export const START_LAUNCHERS: LauncherOption[] = [
  { name: "claude-code", agent: "claude", description: "Claude Code" },
  { name: "codex", agent: "codex", description: "Codex" },
  { name: "agy", agent: "agy", description: "Agy" },
];

export const START_STARTING_LEADER_ID = "m-2/runtime/claude:l-coupon";

/**
 * Shared fixture snapshot for the start page (开始页) mockup:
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
      caps: ["ledger", "folders"],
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
      caps: ["ledger", "folders"],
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
      caps: ["ledger", "folders"],
    },
  ];

  snap.projects = [
    {
      id: "acme-api",
      name: "acme-api",
      keys: ["git:github.com/acme/acme-api"],
      remote: "github.com/acme/acme-api",
      locations: [{ machineId: "m-1", machineName: "my-mac", envId: "runtime", dir: "/home/me/acme-api" }],
      machines: ["my-mac"],
      dirs: ["/home/me/acme-api"],
      git: true,
      branch: "main",
      branches: ["main", "release/2.4", "feat/rate-limit"],
      createdAt: minutesAgo(60 * 24 * 10),
      pinned: true,
      rev: 1,
    },
    {
      id: "web-shop",
      name: "web-shop",
      keys: ["git:github.com/acme/web-shop"],
      remote: "github.com/acme/web-shop",
      locations: [{ machineId: "m-2", machineName: "build-box", envId: "runtime", dir: "/home/me/web-shop" }],
      machines: ["build-box"],
      dirs: ["/home/me/web-shop"],
      git: true,
      branch: "main",
      branches: ["main", "develop", "release/checkout"],
      createdAt: minutesAgo(60 * 24 * 6),
      rev: 1,
    },
    {
      id: "notes",
      name: "notes",
      keys: ["path:m-1/runtime/home/me/notes"],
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
      keys: ["git:github.com/acme/game-client"],
      remote: "github.com/acme/game-client",
      locations: [{ machineId: "m-3", machineName: "my-pc", envId: "wsl:Ubuntu:runtime", dir: "/home/me/game-client" }],
      machines: ["my-pc"],
      dirs: ["/home/me/game-client"],
      git: true,
      branch: "main",
      branches: ["main", "art-assets", "engine-upgrade"],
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
  },
};

export const START_STARTING_SCENARIO: Scenario = {
  title: "开始页：正在建 worktree 并启动 Leader",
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
      cwd: "/home/me/web-shop/.bonfire/worktrees/checkout-coupon-validate",
      agent: "claude",
      launcher: "claude-code",
      model: "Opus 5.5",
      effort: "high",
      permissionMode: "acceptEdits",
      models: MODELS.claude.models,
      efforts: MODELS.claude.efforts,
      role: "leader",
      parentId: keeper?.id,
      attention: "working",
      starting: true,
      worktree: {
        branch: "checkout-coupon-validate",
        baseBranch: "main",
        dir: "/home/me/web-shop/.bonfire/worktrees/checkout-coupon-validate",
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
  },
};
