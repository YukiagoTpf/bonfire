import { expect, test } from "@playwright/test";

const phone = { width: 402, height: 874 };
const fold = { width: 816, height: 616 };
const desktop = { width: 1440, height: 900 };
const app = "/e2e/flows/app.html";

for (const [name, viewport] of Object.entries({ phone, fold, desktop })) {
  test(`${name}: starts on the selected remote computer with the offered worktree capability`, async ({ page }) => {
    // The fold variant keeps the same repo but removes worktree support from its environment.
    const worktrees = name !== "fold";
    await page.setViewportSize(viewport);
    await page.goto(`${app}?scenario=${worktrees ? "start" : "without-worktrees"}`);
    if (name === "desktop") {
      await page.getByRole("button", { name: "新建会话", exact: true }).click();
    } else {
      await page.getByRole("button", { name: "派活", exact: true }).click();
      await page.getByRole("tab", { name: "自己开", exact: true }).click();
    }
    await page.getByRole("tab", { name: "会话", exact: true }).click();
    await page.getByRole("button", { name: /选择电脑和项目.*my-mac/u }).click();
    await page.getByRole("region", { name: "build-box" }).getByRole("button", { name: /^web-shop/u }).click();
    const composer = page.getByRole("textbox", { name: "输入首条消息" });
    await expect(composer).toBeVisible();
    if (worktrees) {
      await page.getByRole("button", { name: "主目录，未开启 worktree" }).click();
      await page.getByRole("switch", { name: "新开 worktree" }).click();
      await page.getByRole("textbox", { name: "分支名" }).fill("flow-check");
      await page.keyboard.press("Escape");
    } else {
      await expect(page.getByRole("button", { name: /worktree/u })).toHaveCount(0);
    }
    const prompt = "Verify the checkout rule";
    await composer.fill(prompt);
    await composer.press("Enter");
    await expect.poll(() => page.evaluate(() => window.flow.starts)).toEqual([
      expect.objectContaining({ machineId: "m-2", envId: "runtime", cwd: "/home/me/web-shop", prompt }),
    ]);
    const input = await page.evaluate(() => window.flow.starts[0]);
    if (worktrees) expect(input?.worktree).toMatchObject({ branch: "flow-check" });
    else expect(input).not.toHaveProperty("worktree");
    await expect(composer).toHaveCount(0);
    await expect(page.getByRole("article").getByText(prompt, { exact: true })).toBeVisible();
  });
}

test("keeps a draft when a question arrives and across phone, fold and desktop", async ({ page }) => {
  await page.setViewportSize(phone);
  await page.goto(`${app}?scenario=conversation`);
  const composer = page.getByRole("textbox", { name: /等这轮结束再发|发消息|给「.+」的话/u });
  const draft = "还没写完的排查草稿";
  await composer.fill(draft);
  await page.evaluate(() => window.flow.receiveQuestion());
  const question = page.getByRole("radiogroup", { name: "接下来先看哪里？" });
  await expect(question).toBeVisible();
  await expect(composer).toHaveValue(draft);

  for (const viewport of [fold, desktop, fold, phone]) {
    await page.setViewportSize(viewport);
    await expect(question).toBeVisible();
    await expect(composer).toHaveValue(draft);
  }
});

test("keeps the final reply visible when the turn completes and the conversation moves to desktop", async ({ page }) => {
  await page.setViewportSize(phone);
  await page.goto(`${app}?scenario=conversation`);
  await expect(page.getByRole("textbox", { name: "等这轮结束再发" })).toBeVisible();
  await page.evaluate(() => window.flow.receiveQuestion());
  await page.getByRole("radio", { name: "先看日志" }).click();
  await expect.poll(() => page.evaluate(() => window.flow.turnState())).toBe("done");
  await expect(page.getByText("好，接着做。", { exact: true })).toBeVisible();
  await page.setViewportSize(desktop);
  await expect(page.getByText("好，接着做。", { exact: true })).toBeVisible();
});

test("phone opens an idle board from 管理 and from 管理 -> 电脑", async ({ page }) => {
  await page.setViewportSize(phone);
  await page.goto(`${app}?scenario=idle-board`);

  // Idle board is not in 需要你 on Home, and stays reachable via 管理.
  await expect(page.locator("[data-need-you-board]")).toHaveCount(0);
  await page.getByRole("button", { name: "管理" }).click();

  const manageBoardBtn = page.locator('[data-board-row="m-1/plugin:plaza"] button').first();
  await expect(manageBoardBtn).toBeVisible();
  await manageBoardBtn.click();
  await expect(page.locator('[data-board-layout="phone"]')).toBeVisible();

  // Back to 管理 -> open machine -> open the same idle board from MachinePage.
  await page.locator('[data-nav-layer="top"] header button').first().click();
  await page.locator('[data-nav-layer="top"]').getByRole("button", { name: /^my-mac/ }).click();
  await page.locator('[data-nav-layer="top"]').getByRole("button", { name: /^Plaza：看板/ }).click();
  await expect(page.locator('[data-board-layout="phone"]')).toBeVisible();
});

test("card zone pages 1/N across pending cards and settles answered cards into receipts", async ({ page }) => {
  await page.setViewportSize(phone);
  await page.goto(`${app}?scenario=conversation`);

  await page.evaluate(() => {
    window.flow.receivePermission();
    window.flow.receiveQuestion();
  });

  const pagerCount = page.locator("[data-card-pager-count]");
  await expect(pagerCount).toHaveText("1 / 2");

  // Page to 2 / 2 (question card), then back to 1 / 2 (permission card).
  await page.getByRole("button", { name: "下一件" }).click();
  await expect(pagerCount).toHaveText("2 / 2");
  await expect(page.getByRole("radiogroup", { name: "接下来先看哪里？" })).toBeVisible();

  await page.getByRole("button", { name: "上一件" }).click();
  await expect(pagerCount).toHaveText("1 / 2");

  // Button order: 拒绝 left, 允许这一次 right.
  const denyBox = await page.getByRole("button", { name: "拒绝" }).boundingBox();
  const allowBox = await page.getByRole("button", { name: "允许这一次" }).boundingBox();
  expect(denyBox).not.toBeNull();
  expect(allowBox).not.toBeNull();
  expect(denyBox!.x).toBeLessThan(allowBox!.x);

  // Answer card 1 -> receipt appears -> advances to remaining question card -> answer -> receipt settles in card zone.
  await page.getByRole("button", { name: "允许这一次" }).click();
  await expect(page.locator('[data-pinned-ask="receipt"] [data-approval-receipt]')).toContainText("已允许这一次：npm run lint");

  await expect(page.getByRole("radiogroup", { name: "接下来先看哪里？" })).toBeVisible();
  await page.getByRole("radio", { name: "先看日志" }).click();
  await expect(page.locator('[data-pinned-ask="receipt"] [data-approval-receipt]')).toContainText("已回答：先看日志");
});

test("composer swaps send and stop while working based on field content", async ({ page }) => {
  await page.setViewportSize(phone);
  await page.goto(`${app}?scenario=conversation`);

  const field = page.getByRole("textbox", { name: "等这轮结束再发" });
  const stopBtn = page.getByRole("button", { name: "中断这一轮" });
  await expect(stopBtn).toBeVisible();

  // Typing swaps primary slot to Send and adds a secondary Stop button.
  await field.fill("先跑一遍单测");
  await expect(page.getByRole("button", { name: "等这轮结束再发" })).toBeVisible();
  await expect(stopBtn).toBeVisible();

  // Clearing returns primary slot to Stop alone.
  await field.fill("");
  await expect(page.getByRole("button", { name: "等这轮结束再发" })).toHaveCount(0);
  await expect(stopBtn).toBeVisible();

  // Clicking Stop interrupts the working turn and restores idle Send.
  await stopBtn.click();
  await expect(page.getByRole("textbox", { name: "发消息" })).toBeVisible();
  await expect(page.getByRole("button", { name: "发送消息" })).toBeVisible();
  await expect(stopBtn).toHaveCount(0);
});

test("phone session ⋯ menu exposes 检视, 改动, 终端, 切到无头 and 结束", async ({ page }) => {
  await page.setViewportSize(phone);
  await page.goto(`${app}?scenario=phone-session`);

  const topLayer = page.locator('[data-nav-layer="top"]');
  await expect(topLayer.locator("[data-phone-session-header]")).toBeVisible();
  await expect(topLayer.locator("[data-phone-session-header]")).toContainText("acme-api · Leader");

  const moreBtn = topLayer.getByRole("button", { name: "修登录超时的更多操作" });
  await moreBtn.click();
  await expect(page.getByRole("menuitem", { name: "检视" })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: "改动" })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: "终端" })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: "切到无头" })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: "结束" })).toBeVisible();

  // Click 「检视」 -> opens Inspector sheet.
  await page.getByRole("menuitem", { name: "检视" }).click();
  const inspector = page.getByRole("dialog", { name: "修登录超时" });
  await expect(inspector).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(inspector).toHaveCount(0);

  // Click 「改动」 -> opens Inspector sheet on the 改动 tab.
  await moreBtn.click();
  await page.getByRole("menuitem", { name: "改动" }).click();
  await expect(page.getByRole("dialog", { name: "修登录超时" }).getByRole("tab", { name: /改动/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await page.keyboard.press("Escape");

  // Click 「切到无头」 -> opens headless move confirmation sheet.
  await moreBtn.click();
  await page.getByRole("menuitem", { name: "切到无头" }).click();
  await expect(page.getByRole("dialog", { name: "切到无头" })).toBeVisible();
  await page.keyboard.press("Escape");

  // Click 「结束」 -> opens disband/end confirm dialog.
  await moreBtn.click();
  await page.getByRole("menuitem", { name: "结束" }).click();
  await expect(page.getByRole("alertdialog", { name: /解散「修登录超时」的队伍？/ })).toBeVisible();
  await page.getByRole("button", { name: "取消" }).click();
});
