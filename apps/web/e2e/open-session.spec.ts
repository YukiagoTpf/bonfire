import { expect, test, type Page } from "@playwright/test";

// Layout I (desktop) & H (narrow): in IA-1 a project row opens its Keeper chat directly;
// without a running Keeper, the bottom composer starts one; an ended Keeper can also resume;
// 「新建任务」 is beside Fire Keeper; Workers fold under a Leader's header.

const wide = async (page: Page, path: string) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(path);
};

test.describe("layout I: start and open Smiths and sessions", () => {
  test("the command palette still opens a project's Keeper composer", async ({ page }) => {
    await wide(page, "/dev/frame/project/no-smith?theme=light");
    const composer = page.getByRole("textbox", { name: /^跟 Keeper/u });
    await composer.click();
    await composer.press("ControlOrMeta+KeyK");
    const palette = page.getByRole("dialog", { name: "跳到" });
    await expect(palette).toBeVisible();
    await palette.getByRole("textbox").fill("web-shop");
    await palette.getByRole("button", { name: /^web-shop(?:，|$)/u }).click();
    await expect(page.getByRole("button", { name: "恢复会话" })).toBeVisible();
    await expect(page.getByRole("textbox", { name: /^跟 Keeper/u })).toBeVisible();
  });

  test("「新建任务」 in the sidebar starts a session in the project's directory and opens it", async ({ page }) => {
    await wide(page, "/dev/frame/project/no-smith?theme=light");
    await page.getByRole("navigation").getByRole("button", { name: "新建任务" }).click();
    const dispatch = page.getByRole("dialog", { name: "新建任务" });
    await dispatch.getByRole("tab", { name: "自己开", exact: true }).click();
    await expect(dispatch.getByRole("button", { name: /选择电脑和项目.*notes/u })).toBeVisible();
    const composer = dispatch.getByRole("textbox", { name: "输入首条消息" });
    const message = "整理下周的读书计划";
    await composer.fill(message);
    await dispatch.getByRole("button", { name: "发送", exact: true }).click();
    await expect(dispatch).toHaveCount(0);
    await expect(page.locator("[data-session-scroller]").getByText(message).first()).toBeVisible();
  });

  test("the light 「新建会话」 button on NoSmith opens NewSessionForm prefilled with the project's location", async ({ page }) => {
    await wide(page, "/dev/frame/project/no-smith?theme=light");
    await page.locator("[data-smith-pane]").getByRole("button", { name: "新建会话" }).click();
    const sheet = page.getByRole("dialog", { name: "新建会话" });
    await expect(sheet).toBeVisible();
    await expect(sheet.getByRole("textbox", { name: "工作目录" })).toHaveValue("/home/me/notes");
    await sheet.getByRole("button", { name: "开启会话" }).click();
    await expect(sheet).toHaveCount(0);
    await expect(page.locator("[data-pane][data-focused] textarea")).toBeVisible();
  });

  test("adding a project opens its Keeper page where a new session can be started", async ({ page }) => {
    await wide(page, "/dev/frame/main/default?theme=light");
    await page.getByRole("navigation").getByRole("button", { name: "添加项目" }).click();
    const sheet = page.getByRole("dialog", { name: "添加项目" });
    await expect(sheet).toBeVisible();
    await expect(sheet.getByRole("textbox", { name: "文件夹" })).toBeFocused();
    await expect(sheet.getByRole("button", { name: "关闭添加项目" })).not.toBeFocused();
    await sheet.locator('button[data-folder-entry="/home/me/work/ui-kit"]').click();
    await sheet.getByRole("button", { name: "添加项目", exact: true }).click();
    await expect(sheet).toHaveCount(0);
    await expect(page.getByText("ui-kit 还没有 Keeper")).toBeVisible();
    await expect(page.locator("[data-smith-pane]").getByRole("button", { name: "新建会话" })).toBeVisible();
  });

  // Below 1100 px (layout H) a Leader's Workers open from the sub-bar sheet (TeamTree + Activity) and push read-only.
  test("a Leader's Workers unfold under its header and open read-only in layout H", async ({ page }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await page.goto("/dev/frame/main/default?theme=light&open=claude:l-login");
    await page.locator("[data-workers-subbar] button").click();
    await page.getByRole("dialog", { name: "团队与动态" }).locator('[data-tree-node="worker"] button').first().click();
    await expect(page.getByRole("region", { name: /^Worker .*，只读$/ })).toBeVisible();
  });
});

for (const width of [402, 1440]) {
  test(`the Keeper composer starts a first conversation at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 874 });
    await page.goto("/dev/frame/project/no-smith?theme=light");
    await expect(page.getByText("notes 还没有 Keeper")).toBeVisible();
    const composer = page.getByRole("textbox", { name: /^跟 Keeper/u });
    await composer.fill("整理一下这周的笔记");
    await composer.press("Enter");
    await expect(page.getByText("notes 还没有 Keeper")).toHaveCount(0);
    await expect(page.locator("[data-session-scroller]").getByText("整理一下这周的笔记").first()).toBeVisible();
    await expect(composer).toHaveCount(0);
    await expect(page.getByRole("textbox")).toBeVisible();
  });

  test(`an ended Keeper can start a fresh conversation at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 874 });
    await page.goto("/dev/frame/project/smith-ended?theme=light");
    await expect(page.getByRole("button", { name: "恢复会话" })).toBeVisible();
    const composer = page.getByRole("textbox", { name: /^跟 Keeper/u });
    await composer.fill("检查新的优惠券规则");
    await page.getByRole("button", { name: "发给 Keeper，开一个新的" }).click();
    await expect(page.locator("[data-session-scroller]").getByText("检查新的优惠券规则").first()).toBeVisible();
    await expect(page.getByRole("button", { name: "恢复会话" })).toHaveCount(0);
    await expect(composer).toHaveCount(0);
  });
}

test("the phone root still opens the dispatch sheet", async ({ page }) => {
  await page.setViewportSize({ width: 402, height: 874 });
  await page.goto("/dev/frame/main/default?theme=light");
  await page.getByRole("button", { name: "新建任务", exact: true }).click();
  await expect(page.getByRole("dialog", { name: "新建任务" })).toBeVisible();
});

test("add project sheet avoids focusing input or close button on touch devices", async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true });
  const page = await context.newPage();
  try {
    await page.goto("/dev/frame/project/add?theme=light");
    const sheet = page.getByRole("dialog", { name: "添加项目" });
    await expect(sheet).toBeVisible();
    await expect(sheet.getByRole("textbox", { name: "文件夹" })).not.toBeFocused();
    await expect(sheet.getByRole("button", { name: "关闭添加项目" })).not.toBeFocused();
  } finally {
    await context.close();
  }
});
