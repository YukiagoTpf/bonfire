import { expect, test } from "@playwright/test";

const desktop = { width: 1440, height: 900 };
const app = "/e2e/flows/app.html";

test.describe("desktop S4 flows (design-system 7.4)", () => {
  test("desktop opens on 本机 with running cards, activity, recent folders, and no solid buttons", async ({ page }) => {
    await page.setViewportSize(desktop);
    await page.goto(`${app}?scenario=start`);

    const overview = page.locator("[data-local-overview]");
    await expect(overview).toBeVisible();
    await expect(overview.getByRole("heading", { name: "本机 · my-mac" })).toBeVisible();
    await expect(overview.locator("[data-machine-chip]").first()).toBeVisible();
    await expect(overview.locator("[data-rhythm]").first()).toBeVisible();
    await expect(overview.locator("[data-activity-timeline]")).toBeVisible();
    await expect(overview.getByText("最近文件夹")).toBeVisible();
    await expect(overview.getByText("在这里新建任务").first()).toBeVisible();
    await expect(overview.locator("button.bg-ink")).toHaveCount(0);
  });

  test("⌘N opens the desktop dispatch side sheet with 给 Keeper and 自己开 modes", async ({ page }) => {
    await page.setViewportSize(desktop);
    await page.goto(`${app}?scenario=start`);

    await expect(page.locator("[data-local-overview]")).toBeVisible();
    await page.keyboard.press("ControlOrMeta+KeyN");

    const dialog = page.getByRole("dialog", { name: "新建任务" });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole("tab", { name: "给 Keeper", exact: true })).toBeVisible();
    const selfStartTab = dialog.getByRole("tab", { name: "自己开", exact: true });
    await expect(selfStartTab).toBeVisible();
    await selfStartTab.click();
    await expect(dialog.getByRole("tab", { name: "Leader", exact: true })).toBeVisible();
    await expect(dialog.getByRole("textbox", { name: /说说要做的事|输入首条消息/u })).toBeVisible();
  });

  test("sidebar pins and expands 本机 while collapsing other computers under a hairline", async ({ page }) => {
    await page.setViewportSize(desktop);
    await page.goto(`${app}?scenario=start`);

    const nav = page.locator("[data-desktop-sidebar]");
    await expect(nav).toBeVisible();
    await expect(nav.locator("[data-local-nav]")).toContainText("本机 · my-mac");
    // Local machine projects are expanded and visible immediately.
    await expect(nav.locator('[data-repo="acme-api"]')).toBeVisible();

    // Other computers section sits below with every remote machine collapsed by default.
    const otherSection = nav.getByRole("region", { name: "其他电脑" });
    await expect(otherSection).toBeVisible();
    const buildBoxToggle = otherSection.locator('[data-machine-toggle="m-2/native"]');
    await expect(buildBoxToggle).toHaveAttribute("aria-expanded", "false");
    await expect(otherSection.locator('[data-repo="web-shop"]')).toHaveCount(0);

    // Expanding a remote computer reveals its projects.
    await buildBoxToggle.click();
    await expect(buildBoxToggle).toHaveAttribute("aria-expanded", "true");
    await expect(otherSection.locator('[data-repo="web-shop"]')).toBeVisible();
  });
});
