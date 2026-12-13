import { expect, test } from "@playwright/test";

// Subagents keep their own row outside the turn's fold (design-system 6): kind, task, state, 「后台」, and while
// running a second line with the latest step and use. Rows line up whether or not they can open (3.5).
test("subagent rows: visible outside the fold, background and progress shown, icons aligned", async ({ page }) => {
  await page.setViewportSize({ width: 1100, height: 1300 });
  await page.goto("/dev/frame/render/gaps?theme=light");
  const rows = page.locator("[data-subagent-row]");
  await expect(rows).toHaveCount(3);
  const background = rows.filter({ hasText: "整理回放工具能做什么" });
  await expect(background).toContainText("Explore");
  await expect(background).toContainText("后台");
  await expect(background).toContainText("Reading docs/replay.md");
  await expect(background).toContainText(/工作中 · /u);
  const running = rows.filter({ hasText: "核对回放时钟和测试样本" });
  await expect(running).toContainText("6 次工具");
  const xs = await rows.evaluateAll((els) => els.map((el) => Math.round(el.getBoundingClientRect().left)));
  expect(new Set(xs).size).toBe(1);
});

test("a finished subagent opens on its steps and the report it handed back", async ({ page }) => {
  await page.setViewportSize({ width: 1100, height: 900 });
  await page.goto("/dev/frame/session/claude?theme=light");
  const row = page.locator("[data-subagent-row]").first();
  await expect(row).toContainText("完成");
  await row.click();
  await expect(page.locator("[data-subagent-report]").first()).toContainText("src/routes/admin.ts:88");
});
