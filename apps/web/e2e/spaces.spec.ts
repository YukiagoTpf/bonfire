import { expect, test } from "@playwright/test";

// Multi-space web E2E against FakeTransport (docs/spaces.md, docs/layout.md §12):
// - pairing a second space from Settings -> 「添加空间」
// - switching spaces in Layout I (desktop) and Layout H (phone)
// - red dot on inactive space with zero content leakage
// - hiding unreachable spaces from switcher while listing 「现在连不上」 in settings
// - active extra space drop -> cache line + fallback on next reachability check
// - zero mixing: same project name (`acme-api`) and per-space drafts stay completely separate

test("desktop Layout I: pairs a second space, switches with red dot, keeps same-name project & drafts isolated, and removes locally", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/dev/frame/spaces/manage-add");

  // Single space at start: switcher must be hidden.
  await expect(page.locator("[data-space-switcher]")).toHaveCount(0);

  // Pair a second space using a kindle link (auto-fills URL + code) against FakeTransport.
  const urlInput = page.getByLabel("Firelink 地址");
  const codeInput = page.getByLabel("一次性配对码");
  await expect(urlInput).toBeVisible();
  await urlInput.fill("bonfire://kindle?hub=https%3A%2F%2Fwork.example.com%3A8443&code=work-code-123");
  await expect(urlInput).toHaveValue("https://work.example.com:8443");
  await expect(codeInput).toHaveValue("work-code-123");

  await page.getByRole("button", { name: "配对并添加" }).click();
  await expect(page.getByText("已添加空间「公司」")).toBeVisible();

  // Switcher now appears at the top of Layout I's sidebar with active 「个人」 and 「公司」 icon + red dot.
  const switcher = page.locator("[data-space-switcher]");
  await expect(switcher).toBeVisible();
  await expect(switcher).toHaveAttribute("data-active-space", "serving");
  await expect(switcher).toContainText("个人");
  const workBtn = page.locator('[data-space-switch="space-work"]');
  await expect(workBtn).toHaveAttribute("aria-label", "切换到空间 公司，有待回答");
  await expect(page.locator('[data-space-dot="space-work"]')).toBeVisible();

  // No mixing: while on 「个人」, company session title and machine are completely absent.
  await page.getByRole("region", { name: "项目" }).getByRole("button", { name: /^acme-api/ }).click();
  await expect(page.locator("[data-smith-pane] header").getByRole("heading", { name: "acme-api" })).toBeVisible();
  await expect(page.locator("[data-smith-pane] header")).toContainText("my-mac");
  await expect(page.locator('[data-tree-session="claude:l-login"]')).toBeVisible();
  await expect(page.getByText("公司内部 acme-api 权限审计")).toHaveCount(0);
  await expect(page.getByText("work-box")).toHaveCount(0);

  // Type a draft in 「个人」's Fire Keeper before switching.
  await page.getByRole("navigation").getByRole("button", { name: "Fire Keeper" }).click();
  const fkComposer = page.locator("textarea").first();
  await fkComposer.fill("个人空间的草稿内容");

  // Switch to 「公司」 space.
  await workBtn.click();
  await expect(switcher).toHaveAttribute("data-active-space", "space-work");
  await expect(switcher).toContainText("公司");

  // Company Fire Keeper draft is empty (never leaked from 「个人」).
  await page.getByRole("navigation").getByRole("button", { name: "Fire Keeper" }).click();
  await expect(page.locator("textarea").first()).toHaveValue("");
  await page.locator("textarea").first().fill("公司空间的独立草稿");

  // Company `acme-api` shows ONLY company sessions and machine (`work-box`), never personal ones.
  await page.getByRole("region", { name: "项目" }).getByRole("button", { name: /^acme-api/ }).click();
  await expect(page.locator("[data-smith-pane] header").getByRole("heading", { name: "acme-api" })).toBeVisible();
  await expect(page.locator("[data-smith-pane] header")).toContainText("work-box");
  await expect(page.locator("[data-tree-session]", { hasText: "公司内部 acme-api 权限审计" })).toBeVisible();
  await expect(page.getByText("修登录超时")).toHaveCount(0);
  await expect(page.getByText("my-mac")).toHaveCount(0);

  // Switch back to 「个人」: personal Fire Keeper draft survived intact.
  await page.locator('[data-space-switch="serving"]').click();
  await expect(switcher).toHaveAttribute("data-active-space", "serving");
  await page.getByRole("navigation").getByRole("button", { name: "Fire Keeper" }).click();
  await expect(page.locator("textarea").first()).toHaveValue("个人空间的草稿内容");

  // Remove 「公司」 in settings: clears local data only and hides switcher again.
  await page.getByRole("button", { name: "设置" }).click();
  await page.getByRole("button", { name: "移除空间 公司" }).click();
  await page.getByRole("button", { name: "移除空间" }).click();
  await expect(page.getByText("已从本浏览器移除「公司」")).toBeVisible();
  await expect(page.locator("[data-space-switcher]")).toHaveCount(0);
});

test("phone Layout H: switches spaces right on Root and keeps red dot", async ({ page }) => {
  await page.setViewportSize({ width: 402, height: 874 });
  await page.goto("/dev/frame/spaces/red-dot");

  // SpaceSwitcher sits on Root directly under the large space title.
  const switcher = page.locator("[data-space-switcher]");
  await expect(switcher).toBeVisible();
  await expect(switcher).toHaveAttribute("data-active-space", "serving");
  await expect(page.locator('[data-space-dot="space-work"]')).toBeVisible();

  // Switch to 「公司」 via the toolbar space switcher dropdown.
  await switcher.click();
  await page.locator('[data-space-switch="space-work"]').click();
  await expect(page.locator("[data-space-switcher]")).toHaveAttribute("data-active-space", "space-work");
  await expect(page.locator("[data-root-list] h1")).toHaveText("公司");
  await page.getByRole("region", { name: "项目" }).getByRole("button", { name: /^acme-api/ }).click();
  const projectScreen = page.locator("[data-project-screen]");
  await expect(projectScreen.getByText("work-box", { exact: true })).toBeVisible();
  await expect(projectScreen.getByText("my-mac")).toHaveCount(0);
});

test("unreachable space stays hidden from switcher, shows 「现在连不上」 in settings, and active drop falls back after next check", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });

  // 1. Unreachable extra space hidden from switcher, visible in Settings with 「现在连不上」.
  await page.goto("/dev/frame/spaces/manage");
  await expect(page.locator("[data-space-switcher]")).toHaveCount(0);
  const workRow = page.locator('[data-space-row="space-work"]');
  await expect(workRow).toBeVisible();
  await expect(workRow).toContainText("现在连不上");

  // 2. Active extra space drops -> keeps cache with 「连不上 公司，显示的是 14:15 的缓存」 + 「重连」 -> next check falls back to 「个人」.
  await page.goto("/dev/frame/spaces/unreachable-cache");
  const line = page.locator("[data-connection-line]").first();
  await expect(line).toBeVisible();
  await expect(line).toContainText("连不上 公司，显示的是 14:15 的缓存");
  await expect(line.getByRole("button", { name: "重连 公司" })).toBeVisible();

  // Trigger next reachability check while still offline -> falls back to serving space 「个人」 and hides switcher.
  await page.evaluate(() => window.bonfireSpacesDemo?.checkReachability());
  await expect(page.locator("[data-space-switcher]")).toHaveCount(0);
  await expect(page.locator("[data-connection-line]")).toHaveCount(0);
});
