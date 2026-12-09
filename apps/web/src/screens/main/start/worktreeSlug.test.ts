import { describe, expect, it } from "vitest";

import { firstSentenceTitle, randomHex4, sanitizeBranchName, worktreePath, worktreeSlug } from "./worktreeSlug";

const FIXED_NOW = new Date(2026, 10, 24, 14, 30).getTime();

describe("worktreeSlug (Rule A)", () => {
  it("extracts up to 3 lowercase ASCII words from the first line, dropping stopwords and pure numbers", () => {
    expect(worktreeSlug("Fix the login timeout on slow DB queries", { now: FIXED_NOW, fallbackHex: "a1b2" })).toBe("fix-login-timeout");
    expect(worktreeSlug("Add rate_limit middleware for acme-api", { now: FIXED_NOW, fallbackHex: "a1b2" })).toBe("add-rate-limit");
    expect(worktreeSlug("Bump 42 cache retry backoff", { now: FIXED_NOW, fallbackHex: "a1b2" })).toBe("bump-cache-retry");
  });

  it("caps extracted ASCII slugs at 28 characters on word boundaries", () => {
    const slug = worktreeSlug("authentication authorization instrumentation", { now: FIXED_NOW, fallbackHex: "a1b2" });
    expect(slug.length).toBeLessThanOrEqual(28);
    expect(slug).toBe("authentication-authorization");
  });

  it("extracts ASCII words from mixed Chinese/English messages without using a Chinese glossary", () => {
    expect(worktreeSlug("优化 WebSocket 重连退避，加 3 秒超时", { now: FIXED_NOW, fallbackHex: "a1b2" })).toBe("websocket");
    expect(worktreeSlug("给 checkout 页面补 coupon 校验", { now: FIXED_NOW, fallbackHex: "a1b2" })).toBe("checkout-coupon");
  });

  it("falls back directly to leader/session-<MMDD>-<4 hex> for empty or pure Chinese messages", () => {
    expect(worktreeSlug("", { role: "leader", now: FIXED_NOW, fallbackHex: "9c4e" })).toBe("leader-1124-9c4e");
    expect(worktreeSlug("   \n  ", { role: "session", now: FIXED_NOW, fallbackHex: "9c4e" })).toBe("session-1124-9c4e");
    // Pure Chinese engineering terms must NOT be translated via any glossary.
    expect(worktreeSlug("给结账页加上优惠券输入和校验", { role: "leader", now: FIXED_NOW, fallbackHex: "9c4e" })).toBe("leader-1124-9c4e");
    expect(worktreeSlug("修复登录超时问题", { role: "session", now: FIXED_NOW, fallbackHex: "beef" })).toBe("session-1124-beef");
  });

  it("uses the caller's per-draft fallbackHex so typing Chinese does not flicker", () => {
    const hex = randomHex4();
    expect(hex).toMatch(/^[0-9a-f]{4}$/u);
    const step1 = worktreeSlug("给结账", { role: "leader", now: FIXED_NOW, fallbackHex: hex });
    const step2 = worktreeSlug("给结账页加上优惠券校验", { role: "leader", now: FIXED_NOW, fallbackHex: hex });
    expect(step1).toBe(`leader-1124-${hex}`);
    expect(step2).toBe(step1);
  });

  it("uses only the first non-empty line", () => {
    expect(worktreeSlug("\n\n修复缓存问题\nSecond line mentions websocket", { role: "leader", now: FIXED_NOW, fallbackHex: "1234" })).toBe(
      "leader-1124-1234",
    );
    expect(worktreeSlug("\n\nFix cache key\nSecond line mentions websocket", { role: "leader", now: FIXED_NOW, fallbackHex: "1234" })).toBe(
      "fix-cache-key",
    );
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
