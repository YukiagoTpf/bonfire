import { describe, expect, it } from "vitest";

import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { workersOf } from "@/model/selectors";

import { buildLeaderTeamTree, buildTeamActivity, summarizeWorkersSubbar } from "./teamActivity";

describe("teamActivity helpers", () => {
  it("formats the Leader Workers sub-bar as 「N 个 Worker 工作中 · M 个待处理」", () => {
    const snap = SCENARIOS.default.snapshot();
    const workers = workersOf(snap, "claude:l-login");
    expect(workers.length).toBe(2);

    // Make both working except one waiting -> 1 running + 1 waiting.
    const oneWait = summarizeWorkersSubbar(snap, workers);
    expect(oneWait.running).toBe(1);
    expect(oneWait.needs).toBe(1);
    expect(oneWait.label).toBe("1 个 Worker 工作中 · 1 个待处理");
    expect(oneWait.mark).toBe("needs");

    // 2 running + 1 waiting -> exact spec copy 「2 个 Worker 在跑 · 1 个等你」.
    const extraRunning = { ...workers[1]!, id: "claude:w-login-3", attention: "working" as const };
    const twoRunningOneWait = summarizeWorkersSubbar(snap, [workers[0]!, workers[1]!, extraRunning]);
    expect(twoRunningOneWait.label).toBe("2 个 Worker 工作中 · 1 个待处理");
    expect(twoRunningOneWait.mark).toBe("needs");

    // All idle -> 「2 个 Worker」.
    const allIdle = summarizeWorkersSubbar(
      snap,
      workers.map((w) => ({ ...w, attention: "quiet" as const, escalation: undefined })),
    );
    expect(allIdle.label).toBe("2 个 Worker");
    expect(allIdle.mark).toBe("idle");
  });

  it("builds TeamTree nodes and completed items for a Leader and its Workers", () => {
    const snap = SCENARIOS.default.snapshot();
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const workers = workersOf(snap, leader.id).map((w, idx) =>
      idx === 1 ? { ...w, ended: true, attention: "quiet" as const } : w,
    );

    const { nodes, completed } = buildLeaderTeamTree(snap, leader, workers);
    expect(nodes).toHaveLength(1);
    expect(nodes[0]?.id).toBe(leader.id);
    expect(nodes[0]?.children).toHaveLength(1);
    expect(completed).toHaveLength(1);
  });

  it("derives newest-first team Activity items from real turns and worker states", () => {
    const snap = SCENARIOS.default.snapshot();
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const workers = workersOf(snap, leader.id);

    const items = buildTeamActivity(snap, leader, workers);
    expect(items.length).toBeGreaterThan(0);
    expect(items.some((item) => item.tone === "needs" || item.actor !== "Leader")).toBe(true);
  });
});
