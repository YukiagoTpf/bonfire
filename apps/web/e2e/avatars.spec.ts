import { expect, test } from "@playwright/test";

// Repo avatars and per-model-family persona images across Layouts H (phone + Fold) and I (desktop).

async function expectImageLoaded(locator: ReturnType<import("@playwright/test").Page["locator"]>) {
  await expect(locator).toBeVisible();
  const ok = await locator.evaluate((el) => {
    const img = el as HTMLImageElement;
    return img.complete && img.naturalWidth > 0;
  });
  expect(ok).toBe(true);
}

test.describe("Repo avatars and model-family persona faces", () => {
  test("phone layout H: renders repo avatar on white backing, persona corner rings, no-emoji repo fallback, and folder/mark fallbacks", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/avatars/agents");

    // acme-api Smith row shows repo avatar image; web-shop Smith row falls back to folder.
    const acmeSmithImg = page.locator('[data-row="claude:k-acme"] [data-project-avatar="repo"] img');
    await expectImageLoaded(acmeSmithImg);
    await expect(page.locator('[data-row="claude:k-acme"] [data-project-avatar="repo"]')).toHaveClass(/bg-avatar-backing/);

    await expect(page.locator('[data-row="codex:k-shop"] [data-project-avatar="folder"]')).toBeVisible();
    await expect(page.locator('[data-row="codex:k-shop"] img')).toHaveCount(0);

    // Claude Leader shows Claude persona face + family ring in the corner.
    const claudeBadge = page.locator('[data-row="claude:l-login"] [data-session-badge="persona"][data-persona-family="claude"]');
    await expect(claudeBadge).toHaveClass(/border-family-claude/);
    await expectImageLoaded(claudeBadge.locator("img"));

    // Unconfigured Grok Leader falls back to AgentMark (no img).
    const grokMark = page.locator('[data-row="grok:l-ci"] [data-session-badge="mark"]');
    await expect(grokMark).toBeVisible();
    await expect(page.locator('[data-row="grok:l-ci"] img')).toHaveCount(0);

    // No-emoji Leader in acme-api uses the repo avatar as its main tile while keeping its Claude persona badge.
    await expectImageLoaded(page.locator('[data-row="claude:l-index"] [data-project-avatar="repo"] img'));
    await expectImageLoaded(
      page.locator('[data-row="claude:l-index"] [data-session-badge="persona"][data-persona-family="claude"] img'),
    );

    // Project heading for acme-api shows repo avatar; web-shop heading shows folder fallback.
    await expectImageLoaded(page.getByRole("button", { name: "打开项目 acme-api" }).locator('[data-project-avatar="repo"] img'));
    await expect(page.getByRole("button", { name: "打开项目 web-shop" }).locator('[data-project-avatar="folder"]')).toBeVisible();

    // Open waiting Worker session from AskPanel -> SessionView header shows GPT persona badge, then return to list.
    await page.locator('[data-row="claude:l-login"] button').first().click();
    await page.getByRole("button", { name: "打开会话" }).click();
    await expectImageLoaded(page.locator('header [data-session-badge="persona"][data-persona-family="gpt"] img'));
    await page.getByRole("button", { name: "回到列表" }).click();

    // Image load error falls back cleanly to colour + folder and AgentMark.
    await acmeSmithImg.evaluate((el) => el.dispatchEvent(new Event("error")));
    await expect(page.locator('[data-row="claude:k-acme"] [data-project-avatar="folder"]')).toBeVisible();

    await claudeBadge.locator("img").evaluate((el) => el.dispatchEvent(new Event("error")));
    await expect(page.locator('[data-row="claude:l-login"] [data-session-badge="mark"]')).toBeVisible();
  });

  test("fold layout H: tree and right session header render repo avatar and persona badge", async ({ page }) => {
    await page.setViewportSize({ width: 816, height: 616 });
    await page.goto("/dev/frame/avatars/agents");

    const tree = page.locator('aside[aria-label="Smith 和 Leader"]');
    await expectImageLoaded(tree.getByRole("button", { name: "打开项目 acme-api" }).locator('[data-project-avatar="repo"] img'));
    await expect(tree.getByRole("button", { name: "打开项目 web-shop" }).locator('[data-project-avatar="folder"]')).toBeVisible();
    await expectImageLoaded(tree.locator('[data-row="claude:l-login"] [data-session-badge="persona"][data-persona-family="claude"] img'));

    // Right detail pane shows SessionView header with Claude persona badge.
    const mainHeader = page.locator("main header");
    await expectImageLoaded(mainHeader.locator('[data-session-badge="persona"][data-persona-family="claude"] img'));
  });

  test("desktop layout I: sidebar, workspace header, session pane, leader board, and project tab render repo avatars and personas", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/dev/frame/avatars/agents");

    const nav = page.getByRole("navigation", { name: "Fire Keeper、项目和设置" });
    await expectImageLoaded(nav.locator('[data-repo="acme-api"] [data-project-avatar="repo"] img'));
    await expect(nav.locator('[data-repo="web-shop"] [data-project-avatar="folder"]')).toBeVisible();

    // Workspace header shows acme-api repo avatar.
    await expectImageLoaded(page.locator('main header [data-project-avatar="repo"] img').first());

    // Open session pane header shows Claude persona corner badge.
    await expectImageLoaded(page.locator('[data-pane] header [data-session-badge="persona"][data-persona-family="claude"] img'));

    // Switch to Smith tab -> LeaderBoard shows persona badge for Claude, no-emoji repo tile for l-index, and AgentMark fallback for Grok.
    await page.getByRole("tab", { name: /Smith/ }).click();
    await expectImageLoaded(
      page.locator('[data-board-row="claude:l-login"] [data-session-badge="persona"][data-persona-family="claude"] img'),
    );
    await expectImageLoaded(page.locator('[data-board-row="claude:l-index"] [data-project-avatar="repo"] img'));
    await expect(page.locator('[data-board-row="grok:l-ci"] [data-session-badge="mark"]')).toBeVisible();

    // Switch to Project tab -> ProjectPage header renders repo avatar.
    await page.getByRole("tab", { name: /acme-api 项目页/ }).click();
    await expectImageLoaded(page.locator('[data-pane] section[aria-label="项目信息"] [data-project-avatar="repo"] img'));
  });
});
