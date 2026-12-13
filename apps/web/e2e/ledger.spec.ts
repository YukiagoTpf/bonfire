import { expect, test } from "@playwright/test";

// L3 end-to-end checks (docs/layout.md §12.7):
// - Project page tabs on H (4 segments) and I (fixed 「项目」 tab, 3 segments)
// - Multi-machine locations + 「还有 N 处」, 「记一条」, paging 「加载更早的流水」
// - Notes: 4 groups, one-tap 「确认」, and 5.12 conflict comparison & retry save
// - Tasks: 6 states, expand criteria & evidence lightbox, folded completed group
// - Owner rename & merge (with confirm dialog)
// - Fire Keeper: 「开一个 Fire Keeper」 sheet (runtime envs, Claude default, ledger cap cwd toggle)
//   and 4-state handoff cards (draft confirm, sending, sent, failed without retry)
// - Legacy hub degradation when hub does not advertise `ledger`

test.describe("L3 project page, ledger and Fire Keeper", () => {
  test("phone layout H: project tabs, locations expand, add log entry, page older entries", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/dev/frame/project/log?theme=light");

    // 3-tab switcher on layout H: 流水 | 沉淀 | 任务 (no duplicate 会话 tab).
    const switcher = page.getByRole("tablist", { name: "项目内容" });
    await expect(switcher.getByRole("tab", { name: "会话" })).toHaveCount(0);
    await expect(switcher.getByRole("tab", { name: "流水" })).toHaveAttribute("aria-selected", "true");
    await expect(switcher.getByRole("tab", { name: "沉淀" })).toBeVisible();
    await expect(switcher.getByRole("tab", { name: "任务" })).toBeVisible();

    // Multi-machine locations: 2 shown + 「还有 1 处」 reveals WSL location.
    const moreLoc = page.getByRole("button", { name: "还有 1 处" });
    await expect(moreLoc).toBeVisible();
    await moreLoc.click();
    await expect(page.getByText("dev-box · wsl:Ubuntu · /home/me/work/acme-api")).toBeVisible();

    // 「记一条」 submits on Enter and clears input.
    const input = page.getByRole("textbox", { name: "记一条流水" });
    await input.fill("发布前确认了数据库连接池上限");
    await input.press("Enter");
    await expect(page.getByText("发布前确认了数据库连接池上限")).toBeVisible();
    await expect(input).toHaveValue("");

    // Paging older entries appends and hides button when done.
    const moreBtn = page.getByRole("button", { name: "加载更早的流水" });
    await expect(moreBtn).toBeVisible();
    await moreBtn.click();
    await expect(page.getByText("main 合并：sessions 查询加慢日志")).toBeVisible();
    await expect(moreBtn).toHaveCount(0);
  });

  test("notes: one-tap confirm and 5.12 conflict flow preserve draft and save on retry", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto("/dev/frame/project/notes?theme=light");

    await expect(page.getByText("2 条沉淀待确认")).toBeVisible();
    await page.getByRole("button", { name: "确认沉淀「sessions 表要不要加索引」" }).click();
    await expect(page.getByText("1 条沉淀待确认")).toBeVisible();

    // Conflict scenario: editing ln-1 first save triggers ConflictError (5.12), shows server copy without dropping draft.
    await page.goto("/dev/frame/project/note-conflict?theme=light");
    const dialog = page.getByRole("dialog", { name: "编辑沉淀" });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText("这条沉淀刚被别处改过")).toBeVisible();
    await expect(dialog.getByText(/最新内容（/)).toBeVisible();
    const bodyBox = dialog.getByRole("textbox", { name: "正文" });
    await bodyBox.fill("数据库 2 秒超时，返回 503 并上报指标。");
    await dialog.getByRole("button", { name: "保存沉淀" }).click();
    // Conflict scenario's FakeTransport triggers ConflictError once, refreshes latest copy, then second save succeeds.
    await expect(dialog.getByText("别处补充：同时记入 Prometheus 指标")).toBeVisible();
    await expect(bodyBox).toHaveValue("数据库 2 秒超时，返回 503 并上报指标。");
    await dialog.getByRole("button", { name: "保存沉淀" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(page.getByText("数据库 2 秒超时，返回 503 并上报指标。")).toBeVisible();
  });

  test("tasks: expands criteria & evidence lightbox and unfolds completed/failed tasks", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto("/dev/frame/project/tasks?theme=light");

    // Layout I fixed 「项目」 tab has 3 segments (no 会话 tab).
    const switcher = page.getByRole("tablist", { name: "项目内容" });
    await expect(switcher.getByRole("tab", { name: "会话" })).toHaveCount(0);
    await expect(switcher.getByRole("tab", { name: "任务" })).toHaveAttribute("aria-selected", "true");

    // Expand review task and open evidence screenshot in Lightbox.
    await page.getByRole("button", { name: /登录失败限速审计/ }).click();
    await expect(page.getByText("连续失败 5 次进入冷却")).toBeVisible();
    await expect(page.getByText("验证工具：npm test -- auth")).toBeVisible();
    await page.getByRole("button", { name: "查看图片 auth-audit.png" }).click();
    await expect(page.getByRole("dialog", { name: "auth-audit.png" })).toBeVisible();
    await page.getByRole("button", { name: "关闭图片预览" }).click();

    // Unfold completed & failed tasks disclosure.
    await page.getByRole("button", { name: /已完成 2 个/ }).click();
    await expect(page.getByText("升级 Node 到 24")).toBeVisible();
    await expect(page.getByText("迁移旧定时任务到队列")).toBeVisible();
  });

  test("desktop layout I: canonical sidebar, bottom 「其他会话」, breadcrumb to Keeper + ⌘I project inspector, and owner rename", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/dev/frame/session/claude?theme=light");

    // Sidebar lists canonical projects, nested Leaders, and each computer's folded 「独行」 row.
    const nav = page.getByRole("navigation", { name: "Fire Keeper、项目和设置" });
    await expect(nav.locator('[data-repo="acme-api"]')).toBeVisible();
    const soloToggle = nav.locator("[data-solo-toggle]").first();
    await expect(soloToggle).toHaveAttribute("aria-expanded", "false");
    await expect(nav.locator('[data-tree-session="claude:s-plan"]')).toHaveCount(0);
    await nav.locator('[data-solo-branch]:has([data-solo-toggle][aria-label*="待处理"]) [data-solo-toggle]').first().click();
    await expect(nav.locator('[data-tree-session="claude:s-plan"]')).toBeVisible();

    // Jump from Leader breadcrumb to Keeper chat, then open inspector to inspect project tabs.
    await page.locator('[data-pane] header').getByRole("button", { name: "acme-api" }).click();
    await expect(page.locator("[data-smith-pane]")).toBeVisible();
    await page.getByRole("button", { name: /打开检视/ }).click();
    const projectInspector = page.locator('aside[aria-label="检视：acme-api"]');
    await expect(projectInspector).toBeVisible();

    // Owner rename sheet updates project title.
    await projectInspector.getByRole("button", { name: "acme-api 的更多操作" }).click();
    await page.getByRole("menuitem", { name: "改项目名" }).click();
    const renameDialog = page.getByRole("dialog", { name: "改项目名" });
    await renameDialog.getByRole("textbox", { name: "项目名字" }).fill("acme-backend");
    await renameDialog.getByRole("button", { name: "保存项目名" }).click();
    await expect(renameDialog).toHaveCount(0);
    await expect(nav.locator('[data-repo="acme-api"]')).toContainText("acme-backend");
  });

  test("Fire Keeper: start sheet defaults to Claude, hides cwd on ledger env, and handoff confirm transitions draft -> sent", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto("/dev/frame/fire-keeper/start?theme=light");

    await expect(page.getByRole("button", { name: "看上次的对话" })).toBeVisible();
    await page.getByRole("button", { name: "开一个 Fire Keeper" }).click();
    const sheet = page.getByRole("dialog", { name: "开一个 Fire Keeper" });
    await expect(sheet).toBeVisible();

    // Claude launcher auto-selected, and cwd input visible on my-mac (no ledger cap).
    const launcherSelect = sheet.getByRole("combobox", { name: "启动配置" });
    await expect(launcherSelect).toContainText("claude-default");
    const cwdInput = sheet.getByRole("textbox", { name: "工作目录" });
    await expect(cwdInput).toBeVisible();

    // Switching to dev-box (which advertises ledger cap) hides cwd and allows starting directly.
    await sheet.getByRole("combobox", { name: "电脑" }).click();
    await page.getByRole("option", { name: /dev-box/ }).click();
    await expect(cwdInput).toHaveCount(0);
    await sheet.getByRole("button", { name: "开启 Fire Keeper" }).click();
    await expect(sheet).toHaveCount(0);
    await expect(page.getByRole("button", { name: "开一个 Fire Keeper" })).toHaveCount(0);

    // 4-state handoffs screen: verify failed has no retry button, confirm draft moves it to sent.
    await page.goto("/dev/frame/fire-keeper/handoffs?theme=light");
    await expect(page.getByText("没交成：电脑 my-mac 离线，未能送达")).toBeVisible();
    await expect(page.getByRole("button", { name: "去 notes Keeper 看看" })).toBeVisible();
    const draftCard = page.locator('[data-handoff="fk-handoff-draft"]');
    await draftCard.getByRole("button", { name: "发给 acme-api Keeper" }).click();
    await expect(page.getByRole("button", { name: /已交给 acme-api Keeper/ })).toBeVisible();
  });

  test("legacy hub without ledger capability hides ledger tabs and owner project mutations", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/dev/frame/project/legacy?theme=light");

    await expect(page.getByRole("tablist", { name: "项目内容" })).toHaveCount(0);
    await expect(page.getByRole("textbox", { name: "记一条流水" })).toHaveCount(0);
    await page.getByRole("button", { name: "acme-api 的更多操作" }).click();
    await expect(page.getByRole("menuitem", { name: "改项目名" })).toHaveCount(0);
    await expect(page.getByRole("menuitem", { name: "合并到别的项目…" })).toHaveCount(0);
  });

  for (const width of [390, 1280]) {
    test(`Fire Keeper swap keeps its old conversation at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/dev/frame/fire-keeper/swap-sheet?theme=light");
      const sheet = page.getByRole("dialog", { name: "换 agent" });
      await expect(sheet.getByRole("radio", { name: "等这一轮结束" })).toBeChecked();
      await sheet.getByRole("combobox", { name: "启动配置" }).click();
      await page.getByRole("option", { name: /claude-default/ }).click();
      await sheet.getByRole("button", { name: "换", exact: true }).click();
      await expect(page.getByText("正在交接…")).toBeVisible();
      await expect(page.getByText("已换成 Claude Code")).toBeVisible();
      await expect(page.getByText("接替了 Antigravity 的 Fire Keeper")).toBeVisible();
      await page.getByRole("button", { name: "看上次的对话" }).click();
      await expect(page.getByRole("heading", { name: "上次的 Fire Keeper 对话" })).toBeVisible();
    });
  }
});
