import { describe, expect, it } from "vitest";

import { firstSentenceTitle, sanitizeBranchName, worktreePath, worktreeSlug } from "./worktreeSlug";

const FIXED_NOW = new Date(2026, 10, 24, 14, 30).getTime();

describe("worktreeSlug", () => {
  it("extracts concise ASCII tokens from English messages and skips stopwords", () => {
    expect(worktreeSlug("Fix the login timeout on slow DB queries", { now: FIXED_NOW })).toBe("fix-login-timeout");
    expect(worktreeSlug("Add rate_limit middleware for acme-api", { now: FIXED_NOW })).toBe("add-rate-limit");
  });

  it("maps Chinese engineering terms to sensible ASCII slugs", () => {
    expect(worktreeSlug("给结账页加上优惠券输入和校验，支持满减", { now: FIXED_NOW })).toBe("checkout-coupon-validate");
    expect(worktreeSlug("修复登录超时问题并补压测", { now: FIXED_NOW })).toBe("fix-login-timeout");
  });

  it("combines Chinese terms and Latin identifiers in source order without duplicates", () => {
    expect(worktreeSlug("优化 WebSocket 重连退避，加 3 秒超时", { now: FIXED_NOW })).toBe("perf-websocket-reconnect");
  });

  it("falls back to role-MMDD-4hex for empty or pure prose Chinese messages", () => {
    const emptyLeader = worktreeSlug("", { role: "leader", now: FIXED_NOW });
    const blankSession = worktreeSlug("   \n  ", { role: "session", now: FIXED_NOW });
    const proseLeader = worktreeSlug("把今天下午讨论的想法顺一遍", { role: "leader", now: FIXED_NOW });
    const proseSession = worktreeSlug("把今天下午讨论的想法顺一遍", { role: "session", now: FIXED_NOW });
    expect(emptyLeader).toMatch(/^leader-1124-[0-9a-f]{4}$/u);
    expect(blankSession).toMatch(/^session-1124-[0-9a-f]{4}$/u);
    expect(proseLeader).toMatch(/^leader-1124-[0-9a-f]{4}$/u);
    expect(proseSession).toMatch(/^session-1124-[0-9a-f]{4}$/u);
    // Deterministic for the same message and distinct from a different message.
    expect(worktreeSlug("把今天下午讨论的想法顺一遍", { role: "leader", now: FIXED_NOW })).toBe(proseLeader);
    expect(worktreeSlug("另外一件纯中文的事情", { role: "leader", now: FIXED_NOW })).not.toBe(proseLeader);
  });

  it("uses only the first non-empty line", () => {
    expect(worktreeSlug("\n\n修复缓存问题\nSecond line mentions unrelated websocket", { now: FIXED_NOW })).toBe("fix-cache");
  });

  it("sanitizes custom branch names into safe ASCII refs", () => {
    expect(sanitizeBranchName("  Feat/Login Timeout!!  ")).toBe("feat/login-timeout");
    expect(sanitizeBranchName("---...---")).toBe("");
  });

  it("builds the worktree preview path under .bonfire/worktrees", () => {
    expect(worktreePath("/home/me/web-shop/", "feat/checkout-coupon")).toBe(
      "/home/me/web-shop/.bonfire/worktrees/feat-checkout-coupon",
    );
    expect(worktreePath("C:\\code\\game-client\\", "fix-shader")).toBe(
      "C:\\code\\game-client\\.bonfire\\worktrees\\fix-shader",
    );
  });

  it("extracts a clean first-sentence title", () => {
    expect(firstSentenceTitle("给结账页加上优惠券校验。后面再看样式")).toBe("给结账页加上优惠券校验");
    expect(firstSentenceTitle("   ")).toBe("新任务");
  });
});
