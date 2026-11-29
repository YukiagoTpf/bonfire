import { expect, test } from "@playwright/test";

// F28: Layout H top-bar capsule & Fire Keeper custom avatar across PhoneH, FoldH, and PcI.

const SAMPLE_RECT_PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAKAAAABkCAIAAACO1KzYAAABDUlEQVR4nO3RsQmAMAAAweyPtRu4lROkcoQ0Ng4ggefgBnj4cZwXYWN7Ab96Bz/zJsbgOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI77DKbK4LgFcZW8rI1Z9d0AAAAASUVORK5CYII=",
  "base64",
);

test.describe("F28 top bar capsule and Fire Keeper avatar", () => {
  test("phone layout H: no left sidebar button, capsule switches pages and tap-on-active opens sidebar", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/fire-keeper/avatar-default");

    // Left round sidebar button is removed.
    await expect(page.getByRole("button", { name: /打开侧边栏：项目/ })).toHaveCount(0);

    const capsule = page.getByRole("tablist", { name: "切换 Fire Keeper 和 Agents" });
    await expect(capsule).toBeVisible();

    const fkTab = capsule.getByRole("tab", { name: /Fire Keeper/ });
    const agentsTab = capsule.getByRole("tab", { name: /Agents/ });
    await expect(fkTab).toHaveAttribute("aria-selected", "true");
    await expect(fkTab.locator('[data-fire-keeper-avatar="default"]')).toBeVisible();
    await expect(agentsTab.locator("[data-agents-dot]")).toBeVisible();

    // Tapping the Fire Keeper avatar while already on Fire Keeper opens the sidebar.
    await fkTab.click();
    const drawer = page.locator('section[aria-label="侧边栏"]');
    await expect(drawer).not.toHaveAttribute("aria-hidden", "true");
    await expect(drawer.getByRole("button", { name: "管理" })).toBeVisible();

    // Close the sidebar via Escape, switch to Agents, then tap avatar to return to Fire Keeper (without opening sidebar).
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveAttribute("aria-hidden", "true");

    await agentsTab.click();
    await expect(agentsTab).toHaveAttribute("aria-selected", "true");
    await expect(fkTab).toHaveAttribute("aria-selected", "false");

    await fkTab.click();
    await expect(fkTab).toHaveAttribute("aria-selected", "true");
    await expect(drawer).toHaveAttribute("aria-hidden", "true");

    // Dedicated screen-reader 「打开侧边栏」 button on the capsule also opens the sidebar.
    const srSidebar = page.getByRole("button", { name: "打开侧边栏", exact: true });
    await srSidebar.focus();
    await srSidebar.press("Enter");
    await expect(drawer).not.toHaveAttribute("aria-hidden", "true");
  });

  test("fold layout H: custom avatar and calm state without Agents red dot", async ({ page }) => {
    await page.setViewportSize({ width: 816, height: 616 });
    await page.goto("/dev/frame/fire-keeper/avatar-custom");

    const capsule = page.getByRole("tablist", { name: "切换 Fire Keeper 和 Agents" });
    await expect(capsule.locator('[data-fire-keeper-avatar="custom"] img')).toBeVisible();
    await expect(capsule.locator("[data-agents-dot]")).toBeVisible();

    await page.goto("/dev/frame/fire-keeper/avatar-calm");
    const calmCapsule = page.getByRole("tablist", { name: "切换 Fire Keeper 和 Agents" });
    await expect(calmCapsule.locator('[data-fire-keeper-avatar="default"]')).toBeVisible();
    await expect(calmCapsule.locator("[data-agents-dot]")).toHaveCount(0);
  });

  test("manage page: owner can upload custom avatar and restore default; non-owner sees picture with no controls", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/fire-keeper/manage-default");

    await expect(page.getByText("默认应用图标")).toBeVisible();
    await expect(page.getByRole("button", { name: "更换头像" })).toBeVisible();
    await expect(page.getByRole("button", { name: "恢复默认" })).toHaveCount(0);

    // Invalid image shows a notice line instead of failing silently (ui-guidelines 5.4, 5.10).
    await page.locator("[data-fire-keeper-avatar-input]").setInputFiles({
      name: "broken.png",
      mimeType: "image/png",
      buffer: Buffer.from("not-a-png"),
    });
    await expect(page.getByRole("alert")).toContainText("没换成功");

    // Pick a non-square raster image: canvas center-crops to 512×512 & uploads, switching preview and top bar to custom.
    await page.locator("[data-fire-keeper-avatar-input]").setInputFiles({
      name: "avatar.png",
      mimeType: "image/png",
      buffer: SAMPLE_RECT_PNG,
    });
    await expect(page.getByText("自定义头像")).toBeVisible();
    await expect(page.getByRole("button", { name: "恢复默认" })).toBeVisible();

    // Return to Fire Keeper and verify the top bar capsule now shows the custom avatar.
    await page.getByRole("button", { name: "返回" }).click();
    await expect(page.locator('header [data-fire-keeper-avatar="custom"] img')).toBeVisible();

    // Open sidebar via avatar tap, re-enter Manage, and restore default.
    await page.getByRole("tab", { name: /Fire Keeper/ }).click();
    await page.getByRole("button", { name: "管理" }).click();
    await page.getByRole("button", { name: "恢复默认" }).click();
    await expect(page.getByText("默认应用图标")).toBeVisible();
    await expect(page.getByRole("button", { name: "恢复默认" })).toHaveCount(0);

    // Non-owner device sees custom avatar with zero change controls (ui-guidelines 1.11).
    await page.goto("/dev/frame/fire-keeper/manage-non-owner");
    await expect(page.getByText("自定义头像")).toBeVisible();
    await expect(page.locator('[data-fire-keeper-avatar="custom"] img').last()).toBeVisible();
    await expect(page.getByRole("button", { name: "更换头像" })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "恢复默认" })).toHaveCount(0);
  });

  test("desktop layout I: always-visible sidebar and Fire Keeper header show custom avatar", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/dev/frame/fire-keeper/avatar-custom");

    const nav = page.getByRole("navigation", { name: "Fire Keeper、项目和设置" });
    await expect(nav.locator('[data-fire-keeper-avatar="custom"] img')).toBeVisible();
    await expect(page.locator('main header [data-fire-keeper-avatar="custom"] img')).toBeVisible();
  });
});
