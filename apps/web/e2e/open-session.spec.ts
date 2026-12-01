import { expect, test, type Page } from "@playwright/test";

// Layout I (desktop) & H (narrow): in IA-1 a project row opens its Smith chat directly;
// without a running Smith, 「派活」 starts one; an ended Smith shows 恢复会话;
// 「新建会话」 is beside Fire Keeper; Workers fold under a Leader's header.

const wide = async (page: Page, path: string) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(path);
};

test.describe("layout I: start and open Smiths and sessions", () => {
  test("a project that never had a Smith opens its dispatch pane and starts one", async ({ page }) => {
    await wide(page, "/dev/frame/project/no-smith?theme=light");
    await expect(page.getByText("notes 还没有 Smith")).toBeVisible();

    const line = page.getByRole("textbox", { name: "派活给 notes Smith" });
    await line.fill("整理一下这周的笔记");
    await line.press("Enter");
    // The Smith runs: the pane turns into its conversation, with the words sent.
    await expect(page.getByText("notes 还没有 Smith")).toHaveCount(0);
    await expect(page.locator("[data-smith-pane]").getByText("整理一下这周的笔记").first()).toBeVisible();
    await expect(page.locator("[data-smith-pane] textarea")).toBeVisible();
  });

  test("the Smith header's 「新任务」 opens the sheet when no Smith runs, and the Smith it starts opens", async ({ page }) => {
    await wide(page, "/dev/frame/project/no-smith?theme=light");
    await page.getByRole("button", { name: "新任务" }).click();
    const sheet = page.getByRole("dialog", { name: "派活" });
    await expect(sheet).toBeVisible();
    await expect(sheet.getByText(/还没有 notes Smith，会在 .+ 上开一个/u)).toBeVisible();
    const line = sheet.getByRole("textbox", { name: "派活给 notes Smith" });
    await line.fill("先看看 README");
    await line.press("Enter");
    await expect(sheet).toHaveCount(0);
    await expect(page.locator('[data-repo="notes"]')).toHaveAttribute("aria-current", "page");
    await expect(page.locator("[data-smith-pane] textarea")).toBeVisible();
  });

  test("an ended Smith's conversation opens in its project view, with 恢复会话", async ({ page }) => {
    await wide(page, "/dev/frame/project/smith-ended?theme=light");
    await expect(page.locator("[data-smith-pane]").getByRole("button", { name: "恢复会话" })).toBeVisible();
    await expect(page.getByRole("button", { name: "新任务" })).toBeVisible();
  });

  test("「新建会话」 in the sidebar starts a session in the project's directory and opens it", async ({ page }) => {
    await wide(page, "/dev/frame/project/no-smith?theme=light");
    await page.getByRole("button", { name: "新建会话" }).click();
    const sheet = page.getByRole("dialog", { name: "新建会话" });
    await expect(sheet).toBeVisible();
    const dir = sheet.getByRole("textbox", { name: "工作目录" });
    await expect(dir).not.toHaveValue("");
    await sheet.getByRole("button", { name: "开启会话" }).click();
    await expect(sheet).toHaveCount(0);
    await expect(page.locator("[data-pane][data-focused] textarea")).toBeVisible();
  });

  // Below 1100 px (layout H) a Leader's Workers fold under its header and open read-only beside/over it.
  test("a Leader's Workers unfold under its header and open read-only in layout H", async ({ page }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await page.goto("/dev/frame/main/default?theme=light&open=claude:l-login");
    await page.getByRole("button", { name: /2 个 Worker/ }).click();
    await page.getByRole("list", { name: "Worker" }).getByRole("button").first().click();
    await expect(page.getByRole("region", { name: /^Worker .*，只读$/ })).toBeVisible();
  });
});
