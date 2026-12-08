import { expect, test } from "@playwright/test";

test.describe("desktop sign-in and local panel", () => {
  test("sign-in validates address, toggles pairing code and advanced options, and waiting state displays QR, code and timer", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1100, height: 760 });
    await page.goto("/dev/frame/desktop/sign-in?theme=light");

    await expect(page.getByRole("heading", { name: "连接 Firelink" })).toBeVisible();
    const address = page.getByLabel("Firelink 地址");
    await address.fill("http://hub.example.com");
    await page.getByRole("button", { name: "申请登录" }).click();
    await expect(address).toHaveAttribute("aria-invalid", "true");
    await expect(page.getByRole("alert")).toContainText("请输入 Firelink 的 HTTPS 地址");

    await page.getByRole("button", { name: "用配对码登录" }).click();
    await expect(page.getByLabel("设备配对码")).toBeVisible();
    await expect(page.getByRole("button", { name: "选择图片" })).toBeVisible();

    await page.getByRole("button", { name: "高级选项" }).click();
    await expect(page.getByLabel("证书指纹（自签证书必填）")).toBeVisible();

    await page.goto("/dev/frame/desktop/waiting?theme=dark");
    await expect(page.getByRole("heading", { name: "在手机上批准" })).toBeVisible();
    await expect(page.getByRole("img", { name: "Bonfire 登录二维码" })).toBeVisible();
    await expect(page.getByText("3817")).toBeVisible();
    await expect(page.getByRole("timer")).toHaveText(/^[45]:[0-5]\d$/u);
  });

  test("local-paired sheet shows daemon state, environments incl. WSL, running agents with state marks, and launches a session", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1100, height: 760 });
    await page.goto("/dev/frame/desktop/local-paired?theme=light");

    const sheet = page.getByRole("dialog", { name: "本机" });
    await expect(sheet).toBeVisible();
    await expect(sheet.getByText("my-mac")).toBeVisible();
    await expect(sheet.getByText("Ubuntu")).toBeVisible();
    await expect(sheet.getByText("WSL", { exact: true })).toBeVisible();
    await expect(sheet.getByText("修登录超时")).toBeVisible();
    await expect(sheet.getByText("查 session 查询为什么慢")).toBeVisible();

    await sheet.getByRole("button", { name: /在 Ubuntu 开启会话/ }).click();
    const wslLauncher = page.getByRole("dialog", { name: "新建会话" });
    await expect(wslLauncher).toBeVisible();
    await expect(wslLauncher.getByRole("combobox", { name: "电脑" })).toContainText("my-mac · WSL (Ubuntu)");
    await expect(wslLauncher.getByRole("combobox", { name: "电脑" })).not.toContainText("本机");
    await wslLauncher.getByRole("button", { name: "返回本机" }).click();

    await sheet.getByRole("button", { name: "新建会话" }).click();
    const launcherDialog = page.getByRole("dialog", { name: "新建会话" });
    await expect(launcherDialog).toBeVisible();
    const envSelect = launcherDialog.getByRole("combobox", { name: "电脑" });
    await expect(envSelect).toContainText("本机 · my-mac");
    const launcherSelect = launcherDialog.getByRole("combobox", { name: "启动配置" });
    await expect(launcherSelect).not.toBeDisabled();
    await launcherDialog.getByRole("textbox", { name: "工作目录" }).fill("/home/me/acme-api");
    await launcherDialog.getByRole("button", { name: "开启会话" }).click();
    await expect(launcherDialog).toHaveCount(0);
    await expect(page.locator("[data-pane][data-focused] textarea")).toBeVisible();
  });
});
