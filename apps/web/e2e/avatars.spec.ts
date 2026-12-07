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

    const root = page.locator("[data-root-list]");
    // acme-api project row shows repo avatar image; web-shop falls back to folder.
    const acmeRepoImg = root.locator('[data-repo="acme-api"] [data-project-avatar="repo"] img');
    await expectImageLoaded(acmeRepoImg);
    await expect(root.locator('[data-repo="acme-api"] [data-project-avatar="repo"]')).toHaveClass(/bg-avatar-backing/);
    const devBoxToggle = root.locator('[data-machine-toggle="m-2/native"]');
    if (await devBoxToggle.getAttribute("aria-expanded") === "false") await devBoxToggle.click();
    await expect(root.locator('[data-repo="web-shop"] [data-project-avatar="folder"]')).toBeVisible();
    await expect(root.locator('[data-repo="web-shop"] img')).toHaveCount(0);

    // Push into acme-api ProjectScreen: Keeper shows repo avatar; Leaders show persona / fallback mark.
    await root.locator('[data-repo="acme-api"]').click();
    const projectScreen = page.locator('[data-project-screen="acme-api"]');
    await expectImageLoaded(projectScreen.locator('[data-row="claude:k-acme"] [data-project-avatar="repo"] img'));

    const claudeBadge = projectScreen.locator('[data-row="claude:l-login"] [data-session-badge="persona"][data-persona-family="claude"]');
    await expect(claudeBadge).toHaveClass(/border-family-claude/);
    await expectImageLoaded(claudeBadge.locator("img"));

    // grok:l-ci belongs to the dev-box checkout, not this local project row.
    await expect(projectScreen.locator('[data-row="grok:l-ci"]')).toHaveCount(0);

    await expectImageLoaded(projectScreen.locator('[data-row="claude:l-index"] [data-project-avatar="repo"] img'));
    await expectImageLoaded(
      projectScreen.locator('[data-row="claude:l-index"] [data-session-badge="persona"][data-persona-family="claude"] img'),
    );

    // Image load error falls back cleanly to AgentMark on Leader row and folder back on Root.
    await claudeBadge.locator("img").evaluate((el) => el.dispatchEvent(new Event("error")));
    await expect(projectScreen.locator('[data-row="claude:l-login"] [data-session-badge="mark"]')).toBeVisible();

    // Tapping waiting Leader opens AskPanel -> 「打开会话」 pushes the Worker session directly with GPT persona badge.
    await projectScreen.locator('[data-row="claude:l-login"] button').first().click();
    await projectScreen.getByRole("button", { name: "打开会话" }).click();
    const sessionLayer = page.locator('[data-nav-layer="top"]');
    await expectImageLoaded(sessionLayer.locator('header [data-session-badge="persona"][data-persona-family="gpt"] img'));
    await sessionLayer.getByRole("button", { name: /^回到列表/ }).click();
    await projectScreen.getByRole("button", { name: /^回到列表/ }).click();

    await acmeRepoImg.evaluate((el) => el.dispatchEvent(new Event("error")));
    await expect(root.locator('[data-repo="acme-api"] [data-project-avatar="folder"]')).toBeVisible();

    // Open the dev-box checkout separately: its Grok leader has no persona image.
    await root.locator('[data-repo="acme-api@m-2/native"]').click();
    const devProject = page.locator('[data-project-screen="acme-api@m-2/native"]');
    await expect(devProject.locator('[data-row="grok:l-ci"] [data-session-badge="mark"]')).toBeVisible();
    await expect(devProject.locator('[data-row="grok:l-ci"] img')).toHaveCount(0);
  });

  test("fold layout H: Root, ProjectScreen, and right detail header render repo avatar and persona badge", async ({ page }) => {
    await page.setViewportSize({ width: 816, height: 616 });
    await page.goto("/dev/frame/avatars/agents");

    const projectScreen = page.locator('[data-project-screen="acme-api"]');
    await expectImageLoaded(projectScreen.locator('[data-row="claude:k-acme"] [data-project-avatar="repo"] img'));
    await expectImageLoaded(
      projectScreen.locator('[data-row="claude:l-login"] [data-session-badge="persona"][data-persona-family="claude"] img'),
    );

    // Right detail header opens on claude:l-login (Claude persona badge); switching to Keeper shows repo avatar.
    const mainHeader = page.locator("main header");
    await expectImageLoaded(mainHeader.locator('[data-session-badge="persona"][data-persona-family="claude"] img'));
    await projectScreen.locator('[data-row="claude:k-acme"] button').first().click();
    await expectImageLoaded(mainHeader.locator('[data-project-avatar="repo"] img'));

    // Pop left pane back to RootList and verify project avatars and folder fallback.
    await projectScreen.getByRole("button", { name: /^回到列表/ }).click();
    const root = page.locator("[data-root-list]");
    await expectImageLoaded(root.locator('[data-repo="acme-api"] [data-project-avatar="repo"] img'));
    const devBoxToggle = root.locator('[data-machine-toggle="m-2/native"]');
    if (await devBoxToggle.getAttribute("aria-expanded") === "false") await devBoxToggle.click();
    await expect(root.locator('[data-repo="web-shop"] [data-project-avatar="folder"]')).toBeVisible();
  });

  test("desktop layout I: sidebar, session pane, Keeper pane, and inspector render repo avatars and personas", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/dev/frame/avatars/agents");

    const nav = page.getByRole("navigation", { name: "Fire Keeper、项目和设置" });
    await expectImageLoaded(nav.locator('[data-repo="acme-api"] [data-project-avatar="repo"] img'));
    const devBoxToggle = nav.locator('[data-machine-toggle="m-2/native"]');
    if (await devBoxToggle.getAttribute("aria-expanded") === "false") await devBoxToggle.click();
    await expect(nav.locator('[data-repo="web-shop"] [data-project-avatar="folder"]')).toBeVisible();

    // Open Leader pane header shows Claude persona corner badge.
    await expectImageLoaded(page.locator('[data-pane] header [data-session-badge="persona"][data-persona-family="claude"] img'));

    // Click acme-api in sidebar -> Keeper pane header shows repo avatar; InlineLeader renders single event line.
    await nav.locator('[data-repo="acme-api"]').click();
    await expectImageLoaded(page.locator('[data-smith-pane] header [data-project-avatar="repo"] img'));
    await expect(nav.locator('[data-tree-session="claude:l-login"]')).toBeVisible();

    // Open Inspector -> ProjectPage header renders repo avatar inside aside inspector.
    await page.getByRole("button", { name: /打开检视/ }).click();
    await expectImageLoaded(page.locator('aside[aria-label="检视：acme-api"] section[aria-label="项目信息"] [data-project-avatar="repo"] img'));
  });
});
