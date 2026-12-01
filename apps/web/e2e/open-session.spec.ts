import { expect, test, type Page } from "@playwright/test";

// Layout I (desktop, docs/layout.md 12.5, 12.7): a project without a running
// Smith still has its Smith tab, where 「派活」 starts one; an ended Smith's
// conversation opens there; 「新建会话」 is in the sidebar. Before this, the
// desktop offered no way to start a Smith and opening an ended one did nothing.

const wide = async (page: Page, path: string) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(path);
};

test.describe("layout I: start and open Smiths and sessions", () => {
  test("a project that never had a Smith starts one from its Smith tab", async ({ page }) => {
    await wide(page, "/dev/frame/project/no-smith?theme=light");
    const smithTab = page.getByRole("tab", { name: /^notes Smith/ });
    await expect(smithTab).toBeVisible();
    await smithTab.click();
    await expect(page.getByText("notes 还没有 Smith")).toBeVisible();

    const line = page.getByRole("textbox", { name: "派活给 notes Smith" });
    await line.fill("整理一下这周的笔记");
    await line.press("Enter");
    // The Smith runs: the tab turns into its conversation, with the words sent.
    await expect(page.getByText("notes 还没有 Smith")).toHaveCount(0);
    await expect(page.locator("[data-smith-pane]").getByText("整理一下这周的笔记").first()).toBeVisible();
    await expect(page.locator("[data-smith-pane] textarea")).toBeVisible();
  });

  test("the tab strip's 「派活」 opens the sheet when no Smith runs, and the Smith it starts opens", async ({ page }) => {
    await wide(page, "/dev/frame/project/no-smith?theme=light");
    await page.getByRole("button", { name: "派活：开一个 notes Smith" }).click();
    const sheet = page.getByRole("dialog", { name: "派活" });
    await expect(sheet).toBeVisible();
    await expect(sheet.getByText(/还没有 notes Smith，会在 .+ 上开一个/u)).toBeVisible();
    const line = sheet.getByRole("textbox", { name: "派活给 notes Smith" });
    await line.fill("先看看 README");
    await line.press("Enter");
    await expect(sheet).toHaveCount(0);
    await expect(page.getByRole("tab", { name: /^notes Smith/ })).toHaveAttribute("aria-selected", "true");
    await expect(page.locator("[data-smith-pane] textarea")).toBeVisible();
  });

  test("an ended Smith's conversation opens in its Smith tab, with 恢复会话", async ({ page }) => {
    await wide(page, "/dev/frame/project/smith-ended?theme=light");
    const smithTab = page.getByRole("tab", { name: /^web-shop Smith/ });
    await smithTab.click();
    await expect(page.locator("[data-smith-pane]").getByRole("button", { name: "恢复会话" })).toBeVisible();
    await expect(page.getByRole("button", { name: "派活：开一个 web-shop Smith" })).toBeVisible();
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

  // Below 1100 px (layout H, a narrow desktop window too) a Leader's Workers were not reachable at all.
  test("a Leader's team opens its Workers in layout H, as on the phone", async ({ page }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await page.goto("/dev/frame/main/default?theme=light&open=claude:l-login");
    const switcher = page.getByRole("tablist", { name: "对话或队伍" });
    await switcher.getByRole("tab", { name: /队伍/ }).click();
    await page.getByRole("button", { name: /^Worker / }).first().click();
    await expect(page.getByRole("button", { name: "接管" })).toBeVisible();
  });
});
