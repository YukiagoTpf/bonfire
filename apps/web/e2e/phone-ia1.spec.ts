import { expect, test } from "@playwright/test";

// Phone & Fold Layout H end-to-end navigation flows (docs/layout.md 14.1–14.6):
// - Root: computer strip, 待处理 (tap opens DecisionSheet -> 看对话), Fire Keeper, per-computer groups, 其他会话, 新建任务 FAB
// - TaskScreen: 56 px header, Worker count pill -> Worker bottom sheet list -> conversation (跟 Worker 说…), ⋯ Inspector sheet
// - ProjectScreen -> Keeper -> 账本 -> back to Root

test.describe("phone layout H navigation", () => {
  test("root renders computer strip, 待处理, Fire Keeper, computer groups, and navigates DecisionSheet -> TaskScreen -> WorkerSheet", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/main/default");

    const root = page.locator("[data-root-list]");
    await expect(root).toBeVisible();
    await expect(root.getByRole("heading", { level: 1 })).toBeVisible();
    await expect(root.locator("[data-machine-strip]")).toBeVisible();
    await expect(root.getByRole("region", { name: "Fire Keeper" })).toBeVisible();
    const needYou = root.getByRole("region", { name: "待处理" });
    await expect(needYou).toBeVisible();
    await expect(root.locator("[data-other-sessions-row]").first()).toBeVisible();

    // Open overflow Decision sheet -> advance to 「修登录超时」 Worker approval -> tap 「看对话」.
    // Opening a Worker approval jumps into the task and lifts the Worker bottom sheet straight to that Worker.
    await needYou.locator("[data-need-you-overflow] button").first().click();
    const decisionSheet = page.getByRole("dialog", { name: "待处理" });
    await expect(decisionSheet).toBeVisible();
    while ((await decisionSheet.locator('[data-decision-card="claude:l-login"]').count()) === 0) {
      await decisionSheet.getByRole("button", { name: "下一张" }).click();
    }
    await decisionSheet.getByRole("button", { name: "看对话" }).click();
    const workerConv = page.locator("[data-worker-sheet-conversation]");
    await expect(workerConv).toBeVisible();
    await expect(workerConv.locator('textarea[placeholder="跟 Worker 说…"]')).toBeVisible();

    // Back from Worker conversation -> Worker list -> close Worker sheet to reveal TaskScreen underneath.
    await page.getByRole("button", { name: "返回 Worker 列表" }).click();
    const workerList = page.locator("[data-worker-sheet-list]");
    await expect(workerList).toBeVisible();
    await page.getByRole("button", { name: "关闭 Worker 面板" }).click();
    await expect(workerList).toHaveCount(0);

    const topLayer = page.locator('[data-nav-layer="top"]');
    await expect(topLayer.locator("header").getByRole("heading", { name: "修登录超时" })).toBeVisible();

    // Re-open Worker bottom sheet via the header Worker count pill.
    await topLayer.locator("[data-worker-count-pill]").click();
    await expect(workerList).toBeVisible();
    await workerList.locator("[data-worker-card]").first().click();
    await expect(workerConv).toBeVisible();
    await page.getByRole("button", { name: "关闭 Worker 面板" }).click();
    await expect(workerConv).toHaveCount(0);

    // Checklist & Diff inspector opens as a bottom sheet from 「⋯」 menu on TaskScreen.
    await page.locator('[data-nav-layer="top"]').getByRole("button", { name: "修登录超时的更多操作" }).click();
    await page.getByRole("menuitem", { name: "检视" }).click();
    const inspectorSheet = page.getByRole("dialog", { name: "修登录超时" });
    await expect(inspectorSheet).toBeVisible();
    await expect(inspectorSheet.getByRole("tab", { name: /清单/ })).toBeVisible();
    await expect(inspectorSheet.getByRole("tab", { name: /改动/ })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(inspectorSheet).toHaveCount(0);

    await page.locator('[data-nav-layer="top"]').getByRole("button", { name: /^返回/ }).click();
    await expect(page.locator("[data-root-list]")).toBeVisible();
  });

  test("project -> Keeper (inspector sheet) -> 账本 / 任务 -> back to Root", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/main/default");

    await page.locator('[data-root-list] [data-repo="acme-api"] button').first().click();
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

  test("iPad landscape touch-only stays on Layout H split view with right-pane contained Worker sheet", async ({
    browser,
    baseURL,
  }) => {
    const context = await browser.newContext({
      baseURL,
      viewport: { width: 1180, height: 820 },
      hasTouch: true,
      isMobile: true,
      locale: "zh-CN",
    });
    const page = await context.newPage();
    await page.goto("/dev/frame/main/default");

    // Layout H root list is on the left column, not Layout I desktop sidebar.
    await expect(page.locator("[data-root-list]")).toBeVisible();
    await page.locator('[data-task-row] button').first().click();

    // Opening Worker sheet stays contained inside the right task pane while keeping the left list visible.
    await page.locator("[data-worker-count-pill]").click();
    await expect(page.locator("[data-worker-sheet-contained]")).toBeVisible();
    await expect(page.locator("[data-root-list]")).toBeVisible();

    await context.close();
  });
});
