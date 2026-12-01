import { expect, test } from "@playwright/test";

// F28: Phone / Fold IA-1 navigation & Fire Keeper custom avatar across PhoneH, FoldH, and PcI.

const SAMPLE_RECT_PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAKAAAABkCAIAAACO1KzYAAABDUlEQVR4nO3RsQmAMAAAweyPtRu4lROkcoQ0Ng4ggefgBnj4cZwXYWN7Ab96Bz/zJsbgOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI77DKbK4LgFcZW8rI1Z9d0AAAAASUVORK5CYII=",
  "base64",
);

test.describe("F28 IA-1 chrome and Fire Keeper avatar", () => {
  test("phone layout H: lands on RootList, pushes Fire Keeper and Manage cleanly without top capsule or sidebar drawer", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/fire-keeper/avatar-default");

    await expect(page.locator("[data-root-list]")).toBeVisible();
    await expect(page.getByRole("tablist", { name: "切换 Fire Keeper 和 Agents" })).toHaveCount(0);
    await expect(page.getByRole("button", { name: /打开侧边栏/ })).toHaveCount(0);

    const fkRow = page.getByRole("region", { name: "Fire Keeper" });
    await expect(fkRow.locator('[data-fire-keeper-avatar="default"]')).toBeVisible();
    await expect(page.getByRole("region", { name: "需要你" })).toBeVisible();

    // Tapping Fire Keeper pushes Fire Keeper chat; tapping back pops to Root.
    await fkRow.getByRole("button", { name: /Fire Keeper/ }).click();
    await expect(page.locator('header [data-fire-keeper-avatar="default"]')).toBeVisible();
    await page.getByRole("button", { name: /回到列表（Bonfire）/ }).click();
    await expect(page.locator("[data-root-list]")).toBeVisible();

    // Nav bar Manage button opens ManagePage.
    await page.getByRole("button", { name: "管理", exact: true }).click();
    await expect(page.getByRole("heading", { name: "管理" })).toBeVisible();
  });

  test("fold layout H: custom avatar in Root and Fire Keeper header, calm state hides 需要你", async ({ page }) => {
    await page.setViewportSize({ width: 816, height: 616 });
    await page.goto("/dev/frame/fire-keeper/avatar-custom");

    await expect(page.locator('[data-root-list] [data-fire-keeper-avatar="custom"] img')).toBeVisible();
    await expect(page.locator('main header [data-fire-keeper-avatar="custom"] img')).toBeVisible();
    await expect(page.getByRole("region", { name: "需要你" })).toBeVisible();

    await page.goto("/dev/frame/fire-keeper/avatar-calm");
    await expect(page.locator('[data-root-list] [data-fire-keeper-avatar="default"]')).toBeVisible();
    await expect(page.getByRole("region", { name: "需要你" })).toHaveCount(0);
  });

  test("manage page: owner can upload custom avatar and restore default; non-owner sees picture with no controls", async ({
    page,
  }) => {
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

    // Pick a non-square raster image: canvas center-crops to 512x512 & uploads, switching Root and Fire Keeper header to custom.
    await page.locator("[data-fire-keeper-avatar-input]").setInputFiles({
      name: "avatar.png",
      mimeType: "image/png",
      buffer: SAMPLE_RECT_PNG,
    });
    await expect(page.getByText("自定义头像")).toBeVisible();
    await expect(page.getByRole("button", { name: "恢复默认" })).toBeVisible();

    // Return to Root and verify custom avatar appears on the Root row and inside Fire Keeper header.
    await page.getByRole("button", { name: /返回/ }).click();
    await expect(page.locator('[data-root-list] [data-fire-keeper-avatar="custom"] img')).toBeVisible();

    await page.getByRole("region", { name: "Fire Keeper" }).getByRole("button", { name: /Fire Keeper/ }).click();
    await expect(page.locator('header [data-fire-keeper-avatar="custom"] img')).toBeVisible();
    await page.getByRole("button", { name: /回到列表（Bonfire）/ }).click();

    // Re-enter Manage and restore default.
    await page.getByRole("button", { name: "管理", exact: true }).click();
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
