import { expect, test, type Page } from "@playwright/test";

// The composer and the queue follow the agent's caps (contract v4,
// ui-guidelines 8.13): every agent can wait for the turn to end (the
// daemon's queue); only one that steers gets the 「忙时」 pill and
// 「立即发送」 on a queued message. Permission modes travel as the
// adapter's ids and read as the agent's names (src/model/words.ts).
// On a phone narrower than 400 px the session page covers the strip with
// every pill on its row (docs/layout.md section 12; compactControls).

test.use({ viewport: { width: 390, height: 844 } });

async function queueOne(page: Page, text: string) {
  const box = page.getByRole("textbox", { name: "等这轮结束再发" });
  await box.fill(text);
  await box.press("Enter");
  const queued = page.getByRole("region", { name: "等这轮结束" });
  await expect(queued.getByText(text)).toBeVisible();
  return queued;
}

test("an agent that cannot steer: no pill; a queued message can only be withdrawn", async ({ page }) => {
  await page.goto("/dev/frame/session/agy?theme=light");
  await expect(page.getByRole("textbox", { name: "等这轮结束再发" })).toBeVisible();
  await page.getByRole("button", { name: "输入选项" }).click();
  await expect(page.getByRole("dialog", { name: "输入选项" })).toBeVisible();
  await expect(page.getByRole("button", { name: /^换忙时发话/ })).toHaveCount(0);
  await page.keyboard.press("Escape");
  const queued = await queueOne(page, "顺便看一下 360 的截图");
  await expect(queued.getByRole("button", { name: /^撤回「/ })).toBeVisible();
  await expect(queued.getByRole("button", { name: /立即发送|的操作/ })).toHaveCount(0);
});

test("an agent that steers: the pill, and a queued message can be sent now or withdrawn", async ({ page }) => {
  await page.goto("/dev/frame/session/busy?theme=light");
  await page.getByRole("button", { name: "输入选项" }).click();
  await expect(page.getByRole("button", { name: "换忙时发话，现在是 忙时：等这轮结束" })).toBeVisible();
  await page.keyboard.press("Escape");
  const queued = await queueOne(page, "基线量完先别改索引");
  await queued.getByRole("button", { name: /^排队的消息「.*」的操作$/ }).click();
  await expect(page.getByRole("menuitem", { name: "立即发送" })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: "撤回" })).toBeVisible();
});

test("permission modes travel as ids and read as the agent's names", async ({ page }) => {
  await page.goto("/dev/frame/session/claude?theme=light");
  await page.getByRole("button", { name: "输入选项" }).click();
  // The default mode has no pill of its own: it is a column of the model pill (design-system 6).
  await expect(page.getByRole("button", { name: /^换权限模式/ })).toHaveCount(0);
  await page.getByRole("button", { name: /^换模型和思考强度，现在是 / }).click();
  await expect(page.locator('[data-pill-column="permission"]').getByRole("menuitemradio")).toHaveText([
    "default",
    "accept edits",
    "plan",
    "auto",
    "don't ask",
    "bypass permissions",
  ]);
  await expect(page.locator('[data-pill-column="effort"]').getByRole("menuitemradio").first()).toBeVisible();
});

test("model menu loads models on demand and shows retryable error on failure", async ({ page }) => {
  await page.goto("/dev/frame/session/fresh?theme=light");
  await page.getByRole("button", { name: "输入选项" }).click();
  await page.getByRole("button", { name: /^换模型.*现在是 Sonnet 5\.5/u }).click();
  await expect(page.getByRole("menuitemradio", { name: "Opus 5.5" })).toBeVisible();
  await page.getByRole("menuitemradio", { name: "Opus 5.5" }).click();
  await expect(page.getByRole("button", { name: /^换模型.*现在是 Opus 5\.5/u })).toBeVisible();

  await page.goto("/dev/frame/session/actions-fail?theme=light");
  await page.getByRole("button", { name: "输入选项" }).click();
  await page.getByRole("button", { name: /^换模型.*现在是 gpt-5\.5/u }).click();
  await expect(page.getByRole("alert")).toContainText("没读到模型列表");
  await expect(page.getByRole("button", { name: "重试读模型列表" })).toBeVisible();
});

test("loading earlier turns prepends older turns and keeps scroll position", async ({ page }) => {
  await page.goto("/dev/frame/session/earlier?theme=light");
  const scroller = page.locator("[data-session-scroller]").filter({ hasText: "修登录超时" });
  const btn = scroller.getByRole("button", { name: "加载更早的对话" });
  // Scroll to top where 「加载更早的对话」 sits.
  await scroller.evaluate((el) => {
    el.scrollTop = 0;
  });
  await expect(btn).toBeVisible();
  const firstTurnBefore = scroller.locator("ol > li").first();
  const textBefore = await firstTurnBefore.innerText();
  const topBefore = await firstTurnBefore.evaluate((el) => el.getBoundingClientRect().top);

  await btn.click();
  await expect(scroller.getByText("先看一下最近一周登录接口的慢查询日志。")).toBeVisible();
  // The original first turn stays in the same place on screen (scrollTop shifted by prepended height).
  const sameTurn = scroller.locator("ol > li", { hasText: textBefore.split("\n")[0] ?? "" }).first();
  const topAfter = await sameTurn.evaluate((el) => el.getBoundingClientRect().top);
  expect(Math.abs(topAfter - topBefore)).toBeLessThan(8);

  // Second page finishes history and hides the button.
  await scroller.evaluate((el) => {
    el.scrollTop = 0;
  });
  await btn.click();
  await expect(scroller.getByText("我先从入口网关日志和数据库慢查询开始看", { exact: false })).toBeVisible();
  await expect(btn).toHaveCount(0);
});

test("withdrawing a queued message puts it back into the composer without clobbering an unsaved draft", async ({ page }) => {
  await page.goto("/dev/frame/session/agy?theme=light");
  const box = page.getByRole("textbox", { name: "等这轮结束再发" });
  const queued = await queueOne(page, "第一条排队消息");
  await queueOne(page, "第二条排队消息");

  // Empty composer: withdrawn message fills it.
  await queued.getByRole("button", { name: "撤回「第一条排队消息」" }).click();
  await expect(box).toHaveValue("第一条排队消息");

  // Unsaved draft already in composer: withdrawing another appends on a new line instead of clobbering.
  await box.fill("正在写的草稿");
  await queued.getByRole("button", { name: "撤回「第二条排队消息」" }).click();
  await expect(box).toHaveValue("正在写的草稿\n第二条排队消息");
});

test("turn images open in lightbox and HTML files stay downloadable without iframe", async ({ page }) => {
  await page.goto("/dev/frame/session/media?theme=light");
  const thumb = page.getByRole("button", { name: "查看图片 layout-after.png" });
  await expect(thumb).toBeVisible();
  await thumb.click();
  await expect(page.getByRole("dialog", { name: "layout-after.png" })).toBeVisible();
  await page.getByRole("button", { name: "关闭图片预览" }).click();
  await expect(page.getByRole("dialog", { name: "layout-after.png" })).toHaveCount(0);

  const htmlLink = page.getByRole("link", { name: "下载 report.html" });
  await expect(htmlLink).toHaveAttribute("download", "report.html");
  await expect(page.locator("iframe")).toHaveCount(0);
});

test("form card validates required fields and submits a FormDecision", async ({ page }) => {
  await page.goto("/dev/frame/session/form?theme=light");
  const submit = page.getByRole("button", { name: "提交表单" });
  await expect(submit).toBeVisible();
  // Missing required field blocks submit and shows a Chinese validation error.
  await submit.click();
  await expect(page.getByRole("alert")).toContainText("请填写「变更说明」");

  await page.getByRole("textbox", { name: /^变更说明/ }).fill("上线 slog 日志改造");
  await page.getByRole("combobox", { name: /^目标环境/ }).click();
  await page.getByRole("option", { name: "线上环境" }).click();
  await submit.click();
  await expect(page.locator("[data-session-scroller]").getByText(/已提交：.*线上环境.*上线 slog 日志改造/)).toBeVisible();
});
