import { expect, test } from "@playwright/test";

// Phone & Fold IA-1 end-to-end navigation flows:
// - Root: Fire Keeper, 需要你 (tap jumps & scrolls to question), 项目, 独行
// - ProjectScreen: computers, Keeper first, live Leaders, 账本 / 任务
// - Conversation: Leader's single Workers bar -> bottom sheet -> pushed read-only Worker
// - Bottom sheet inspector for Keeper & Leader

test.describe("phone IA-1 navigation", () => {
  test("root renders Fire Keeper, 待处理, 项目, 其他会话 and jumping from 待处理 scrolls to the question", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/main/default");

    const root = page.locator("[data-root-list]");
    await expect(root).toBeVisible();
    await expect(root.getByRole("heading", { name: "Bonfire" })).toBeVisible();
    await expect(root.getByRole("region", { name: "Fire Keeper" })).toBeVisible();
    const needYou = root.getByRole("region", { name: "待处理" });
    await expect(needYou).toBeVisible();
    await expect(root.getByRole("region", { name: "项目" })).toBeVisible();
    await expect(root.locator("[data-solo-branch]").first()).toBeVisible();

    // Jump straight from 需要你 to a waiting Leader conversation and check the question card is visible.
    await needYou.locator('[data-row="grok:l-ci"] button').first().click();
    const askLayer = page.locator('[data-nav-layer="top"]');
    await expect(askLayer.locator("header").getByRole("heading", { name: "CI 提速到 5 分钟内" })).toBeVisible();
    await expect(askLayer.locator("[data-pending-card]").first()).toBeInViewport();
    await askLayer.getByRole("button", { name: /回到列表（Bonfire）/ }).click();

    // Open overflow Decision sheet -> advance to 「修登录超时」 -> open its conversation.
    await needYou.locator("[data-need-you-overflow] button").first().click();
    const decisionSheet = page.getByRole("dialog", { name: "决定" });
    await expect(decisionSheet).toBeVisible();
    while ((await decisionSheet.locator('[data-decision-card="claude:l-login"]').count()) === 0) {
      await decisionSheet.getByRole("button", { name: "下一张" }).click();
    }
    await decisionSheet.getByRole("button", { name: "打开会话" }).click();
    const topLayer = page.locator('[data-nav-layer="top"]');
    await expect(topLayer.locator("header").getByRole("heading", { name: "修登录超时" })).toBeVisible();
    await expect(topLayer.locator("[data-pending-card]").first()).toBeInViewport();

    // Leader Workers bar opens bottom sheet (TeamTree + Activity) -> tapping a Worker pushes read-only WorkerScreen -> back pops to Leader.
    await topLayer.locator("[data-workers-subbar] button").click();
    const workersSheet = page.getByRole("dialog", { name: "团队与动态" });
    await expect(workersSheet).toBeVisible();
    await expect(workersSheet.locator("[data-team-tree]")).toBeVisible();
    await expect(workersSheet.locator("[data-activity-timeline]")).toBeVisible();
    await workersSheet.locator('[data-tree-node="worker"] button').first().click();

    const workerLayer = page.locator('[data-nav-layer="top"]');
    await expect(workerLayer.getByRole("region", { name: /^Worker .*，只读$/ })).toBeVisible();
    await expect(workerLayer.locator("[data-worker-subbar]")).toContainText("修登录超时 的 Worker · 只读");
    await workerLayer.getByRole("button", { name: /回到列表（修登录超时）/ }).click();

    // Checklist & Diff inspector opens as a bottom sheet from single 「⋯」 menu on Leader.
    await page.locator('[data-nav-layer="top"]').getByRole("button", { name: "修登录超时的更多操作" }).click();
    await page.getByRole("menuitem", { name: "检视" }).click();
    const inspectorSheet = page.getByRole("dialog", { name: "修登录超时" });
    await expect(inspectorSheet).toBeVisible();
    await expect(inspectorSheet.getByRole("tab", { name: /清单/ })).toBeVisible();
    await expect(inspectorSheet.getByRole("tab", { name: /改动/ })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(inspectorSheet).toHaveCount(0);

    await page.locator('[data-nav-layer="top"]').getByRole("button", { name: /回到列表（Bonfire）/ }).click();
    await expect(page.locator("[data-root-list]")).toBeVisible();
  });

  test("project -> Keeper (inspector sheet) -> 账本 / 任务 -> back to Root", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/main/default");

    await page.locator('[data-root-list] [data-repo="acme-api"]').click();
    const projectScreen = page.locator('[data-project-screen="acme-api"]');
    await expect(projectScreen).toBeVisible();
    await expect(projectScreen.getByRole("heading", { name: "acme-api" })).toBeVisible();
    await expect(projectScreen.getByRole("region", { name: "Keeper" })).toBeVisible();
    await expect(projectScreen.getByRole("region", { name: "账本与任务" })).toBeVisible();

    // Tap Keeper -> open bottom-sheet ProjectPage inspector from 「⋯」 menu -> close -> back to ProjectScreen.
    await projectScreen.getByRole("region", { name: "Keeper" }).locator('[data-row="claude:k-acme"] button').first().click();
    await page.locator('[data-nav-layer="top"]').getByRole("button", { name: /的更多操作$/ }).click();
    await page.getByRole("menuitem", { name: "检视" }).click();
    const smithSheet = page.getByRole("dialog", { name: "acme-api" });
    await expect(smithSheet).toBeVisible();
    await smithSheet.getByRole("tab", { name: "流水" }).waitFor();
    await page.keyboard.press("Escape");
    await expect(smithSheet).toHaveCount(0);
    await page.locator('[data-nav-layer="top"]').getByRole("button", { name: /回到列表（acme-api）/ }).click();

    // Tap 账本 entry -> opens ProjectPage -> back returns to ProjectScreen -> back returns to Root.
    await projectScreen.getByRole("button", { name: /^账本/ }).click();
    await expect(page.locator('[data-nav-layer="top"]').getByRole("tab", { name: "流水" })).toBeVisible();
    await page.locator('[data-nav-layer="top"]').getByRole("button", { name: "返回" }).click();
    await projectScreen.getByRole("button", { name: /回到列表（Bonfire）/ }).click();
    await expect(page.locator("[data-root-list]")).toBeVisible();
  });
});
