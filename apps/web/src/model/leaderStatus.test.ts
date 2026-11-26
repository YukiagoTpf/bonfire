import { describe, expect, it } from "vitest";

import { SCENARIOS } from "@/dev/fixtures/scenarios";

import { ALL_LEADER_STATUS_PARTS, leaderStatus, leaderStatusSpoken } from "./leaderStatus";

const snap = SCENARIOS.default.snapshot();
const byId = (id: string) => {
  const s = snap.sessions.find((x) => x.id === id);
  if (!s) throw new Error(id);
  return s;
};

describe("leaderStatus", () => {
  it("a working Leader: its running step, to-dos, lines, turn time and Workers", () => {
    const status = leaderStatus(byId("claude:l-login"), snap.now);
    expect(status.doing).toBe("正在跑 npm test");
    expect(status.recent).toBe("Bash npm test");
    expect(status.todos).toEqual({ done: 3, total: 5 });
    expect(status.lines).toEqual({ added: 9, removed: 1 });
    expect(status.time).toEqual({ since: byId("claude:l-login").turnStartedAt, now: snap.now, style: "for" });
    expect(status.workers).toEqual({ total: 2, failed: 0 });
  });

  it("a Leader that is not working: its brief, how long since it moved, a failed Worker", () => {
    const ci = byId("grok:l-ci");
    const status = leaderStatus(ci, snap.now);
    expect(status.doing).toBe("依赖缓存能省 3 分钟");
    expect(status.time).toEqual({ since: ci.updatedAt, now: snap.now, style: "ago" });
    expect(status.workers).toEqual({ total: 1, failed: 1 });
  });

  it("leaves out what is not there", () => {
    const status = leaderStatus(byId("claude:l-coupon"), snap.now);
    expect(status.lines).toBeUndefined();
    expect(status.workers).toBeUndefined();
    const bare = leaderStatus({ ...byId("claude:l-coupon"), brief: undefined, todos: undefined, recent: undefined }, snap.now);
    expect(bare.doing).toBe("");
    expect(bare.todos).toBeUndefined();
    expect(bare.recent).toBeUndefined();
  });

  it("reads out as words", () => {
    const spoken = leaderStatusSpoken(leaderStatus(byId("grok:l-ci"), snap.now), new Set(ALL_LEADER_STATUS_PARTS));
    expect(spoken).toBe("依赖缓存能省 3 分钟，待办做完 2 项，共 4 项，加了 18 行，删了 4 行，1 个 Worker，1 个出错");
  });
});
