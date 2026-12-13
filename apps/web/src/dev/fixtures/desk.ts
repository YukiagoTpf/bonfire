import type { HubSnapshot } from "@/model/types";

import { withQuietProjects } from "./quietProjects";
import { SCENARIOS, type Scenario } from "./scenarios";

/**
 * Multi-Leader desktop task snapshot for Gallery & multi-width visual review (layout.md 13.5-13.8):
 * - Task `t-login` has 2 or 3 Leaders (Claude Code, Codex, optionally Pi) with inline launched Workers.
 * - Includes open Workers across states (error, needs, working) plus a finished Worker for 「已完成 1」.
 */
export function deskMultiLeaderSnapshot(leaderCount: 2 | 3 = 2): HubSnapshot {
  const snap = structuredClone(SCENARIOS.default.snapshot());
  const l1 = snap.sessions.find((s) => s.id === "claude:l-login")!;
  l1.attention = "quiet";
  l1.working = false;
  l1.waitingForWorkers = true;
  l1.permissionMode = "auto";
  l1.caps.permissionModes = ["default", "acceptEdits", "plan", "auto"];
  l1.caps.livePermissionSwitch = true;
  l1.caps.liveEffortSwitch = true;
  l1.efforts = ["low", "medium", "high"];
  l1.effort = "high";

  const w1 = snap.sessions.find((s) => s.id === "codex:w-login-1")!;
  const w2 = snap.sessions.find((s) => s.id === "claude:w-login-2")!;

  const wErr = {
    ...structuredClone(w2),
    id: "pi:w-login-err",
    agent: "pi" as const,
    title: "检查迁移脚本",
    parentId: l1.id,
    taskId: "t-login",
    attention: "quiet" as const,
    working: false,
    model: "deepseek-v4-pro",
    effort: "medium",
    brief: { goal: "检查迁移脚本", now: "校验失败：连接超时" },
  };

  const wDone = {
    ...structuredClone(w2),
    id: "grok:w-login-done",
    agent: "grok" as const,
    title: "补齐会话单测",
    parentId: l1.id,
    taskId: "t-login",
    ended: true,
    finishedAt: snap.now - 120_000,
    attention: "archived" as const,
    working: false,
    model: "grok-5",
    brief: { goal: "补齐会话单测", now: "46 个用例全部通过" },
    lastText: "46 个用例全部通过，未发现回归。",
  };

  const l2 = {
    ...structuredClone(l1),
    id: "codex:l-login-2",
    agent: "codex" as const,
    title: "压测和验证",
    titleByUser: true,
    attention: "working" as const,
    working: true,
    waitingForWorkers: false,
    model: "gpt-5.5",
    effort: "high",
    permissionMode: "default",
    brief: { goal: "压测和验证", now: "正在运行 500 并发登录压测" },
  };

  const leaderIds = [l1.id, l2.id];
  snap.sessions.push(wErr, wDone, l2);

  snap.details[wErr.id] = {
    queued: [],
    background: [],
    turns: [
      {
        id: "t-desk-w-err-1",
        cause: "team",
        prompt: "检查线上登录表索引迁移脚本是否有锁表风险。",
        startedAt: snap.now - 180_000,
        endedAt: snap.now - 90_000,
        state: "done",
        blocks: [
          {
            id: "b-desk-err",
            kind: "notice",
            tone: "error",
            text: "psql 连接超时：测试库端口未响应",
          },
        ],
      },
    ],
  };

  snap.details[wDone.id] = {
    queued: [],
    background: [],
    turns: [
      {
        id: "t-desk-w-done-1",
        cause: "team",
        prompt: "补齐登录会话过期的回归单测。",
        startedAt: snap.now - 360_000,
        endedAt: snap.now - 150_000,
        state: "done",
        blocks: [
          {
            id: "b-desk-done",
            kind: "text",
            text: "46 个用例全部通过，覆盖了令牌过期和刷新路径。",
          },
        ],
      },
    ],
  };

  snap.details[l2.id] = {
    queued: [],
    background: [],
    turns: [
      {
        id: "t-desk-l2-1",
        cause: "you",
        prompt: "同步跑一轮 500 并发压测，确认加索引后的 P99 耗时。",
        startedAt: snap.now - 240_000,
        state: "running",
        blocks: [
          {
            id: "b-desk-l2-text",
            kind: "text",
            text: "已启动基准脚本，正在收集 P95 与 P99 数据。",
          },
        ],
      },
    ],
  };

  if (leaderCount === 3) {
    const l3 = {
      ...structuredClone(l1),
      id: "pi:l-login-3",
      agent: "pi" as const,
      title: "审计和文档",
      titleByUser: true,
      attention: "quiet" as const,
      working: false,
      waitingForWorkers: false,
      model: "deepseek-v4-pro",
      effort: "medium",
      permissionMode: "default",
      brief: { goal: "审计和文档", now: "等待压测结论后更新文档" },
      lastText: "索引变更清单和回滚步骤已整理好。",
    };
    leaderIds.push(l3.id);
    snap.sessions.push(l3);
    snap.details[l3.id] = {
      queued: [],
      background: [],
      turns: [
        {
          id: "t-desk-l3-1",
          cause: "you",
          prompt: "整理索引变更清单和回滚说明。",
          startedAt: snap.now - 300_000,
          endedAt: snap.now - 200_000,
          state: "done",
          blocks: [
            {
              id: "b-desk-l3-text",
              kind: "text",
              text: "索引变更清单和回滚步骤已整理好，等压测数据出来后补进发布说明。",
            },
          ],
        },
      ],
    };
  }

  const l1Detail = snap.details[l1.id];
  if (l1Detail?.turns[0]) {
    l1Detail.turns[0].launchedWorkers = [wErr.id, w1.id, w2.id, wDone.id];
  }

  snap.tasks = snap.tasks.map((t) =>
    t.id === "t-login" ? { ...t, leaderSessionIds: leaderIds } : t,
  );
  return snap;
}

export const DESK_TWO_LEADER_SCENARIO: Scenario = {
  title: "桌面双 Leader 任务",
  snapshot: () => withQuietProjects(deskMultiLeaderSnapshot(2)),
  fake: { instantLaunchers: true },
};

export const DESK_THREE_LEADER_SCENARIO: Scenario = {
  title: "桌面三 Leader 任务",
  snapshot: () => deskMultiLeaderSnapshot(3),
  fake: { instantLaunchers: true },
};
