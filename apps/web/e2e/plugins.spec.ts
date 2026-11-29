import { expect, test } from "@playwright/test";

test.describe("Machine plugins UI (docs/layout.md 12.8)", () => {
  test("hides Plugins row for non-owner devices and hubs without plugins capability (ui-guidelines 1.11)", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });

    // Non-owner device in ManagePage: Plugins row must be hidden.
    await page.goto("/dev/frame/plugins/non-owner");
    await expect(page.getByRole("heading", { name: "管理" })).toBeVisible();
    await expect(page.getByRole("button", { name: "插件" })).toHaveCount(0);

    // Owner on hub without `plugins` capability: Plugins row must also be hidden.
    await page.goto("/dev/frame/plugins/no-cap");
    await expect(page.getByRole("heading", { name: "管理" })).toBeVisible();
    await expect(page.getByRole("button", { name: "插件" })).toHaveCount(0);

    // Owner on desktop Layout I with `plugins` capability: visible inside Settings -> ManagePage.
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/dev/frame/fire-keeper/manage-default");
    await expect(page.getByRole("button", { name: "插件" })).toBeVisible();
    await page.getByRole("button", { name: "插件" }).click();
    await expect(page.getByRole("heading", { name: "插件" })).toBeVisible();
  });

  test("renders installed problems, offline/unsupported machines, config form, and write-only secrets", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/plugins/installed");

    // Installed plugins with problem notices on my-mac.
    await expect(page.getByText("缺少必填密钥 WEBHOOK_SIGNING_KEY")).toBeVisible();

    // Switch to offline machine and unsupported machine.
    await page.getByRole("button", { name: /dev-box/ }).click();
    await expect(page.getByText("这台电脑离线了，连上后才能管理插件。")).toBeVisible();

    await page.getByRole("button", { name: /legacy-box/ }).click();
    await expect(page.getByText(/这台电脑不支持远程管理插件/)).toBeVisible();

    // Switch back to my-mac and open work-im detail.
    await page.getByRole("button", { name: /my-mac/ }).click();
    await page.getByRole("button", { name: "打开插件 work-im" }).click();
    await expect(page.getByRole("heading", { name: "work-im" })).toBeVisible();

    // Save typed config (int validation + valid update).
    const pollInput = page.locator("#plugin-cfg-work-im-poll_interval_sec");
    await pollInput.fill("not-an-int");
    await page.getByRole("button", { name: "保存配置" }).click();
    await expect(page.getByText("请填写整数")).toBeVisible();

    await pollInput.fill("90");
    await page.getByRole("button", { name: "保存配置" }).click();
    await expect(page.getByText("已保存配置")).toBeVisible();

    // Write-only secret: set unset secret, verify type=password + autocomplete=off, value never echoed back.
    const secretSection = page.getByRole("region", { name: "插件密钥" });
    await expect(secretSection.getByText("已设置")).toBeVisible();
    await expect(secretSection.getByText("未设置")).toBeVisible();
    await secretSection.getByRole("button", { name: "设置" }).click();

    const secretInput = page.locator("#plugin-secret-input");
    await expect(secretInput).toHaveAttribute("type", "password");
    await expect(secretInput).toHaveAttribute("autocomplete", "off");
    const secretVal = "shh-do-not-echo-98765";
    await secretInput.fill(secretVal);
    await page.getByRole("button", { name: "保存密钥" }).click();

    await expect(page.getByText("已更新密钥 WEBHOOK_SIGNING_KEY")).toBeVisible();
    await expect(page.getByText(secretVal)).toHaveCount(0);
    // Re-opening secret sheet must show empty input.
    await secretSection.getByRole("button", { name: "更换" }).last().click();
    await expect(page.locator("#plugin-secret-input")).toHaveValue("");
  });

  test("handles install preview, expired token re-preview, source management, uninstall with purge, and audit pagination", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/dev/frame/plugins/installed");

    // Audit pagination: load more entries.
    const loadMore = page.getByRole("button", { name: "加载更多" });
    await expect(loadMore).toBeVisible();
    await loadMore.click();
    await expect(loadMore).toHaveCount(0);

    // Add a dir source.
    await page.getByRole("button", { name: "添加来源" }).click();
    await page.getByRole("tab", { name: "本机目录" }).click();
    await page.locator("#plugin-src-name").fill("my-local");
    await page.locator("#plugin-src-path").fill("/opt/my-local-plugins");
    await page.getByRole("button", { name: "保存来源" }).click();
    await expect(page.getByText("已添加来源 my-local")).toBeVisible();

    // Browse available plugins in internal source -> install -> preview sheet -> confirm install.
    await page.getByRole("button", { name: "查看来源 internal 的可用插件" }).click();
    await expect(page.getByText("ops-alerts", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "安装" }).click();

    await expect(page.getByRole("heading", { name: "安装预览" })).toBeVisible();
    await expect(page.getByText("network:alerts.example.com")).toBeVisible();
    await page.getByRole("button", { name: "确认安装" }).click();
    await expect(page.getByText("已安装 ops-alerts")).toBeVisible();

    // Expired upgrade preview sheet offers re-preview (6.6).
    await page.goto("/dev/frame/plugins/preview-expired");
    await expect(page.getByText(/确认令牌已过期/)).toBeVisible();
    await expect(page.getByRole("button", { name: "重新预览" })).toBeVisible();

    // Destructive uninstall with purge checkbox.
    await page.goto("/dev/frame/plugins/config");
    await page.getByRole("button", { name: "卸载插件" }).click();
    await page.getByLabel(/同时删除数据/).check();
    await page.getByRole("dialog").getByRole("button", { name: "卸载插件" }).click();
    await expect(page.getByRole("heading", { name: "插件" })).toBeVisible();
    await expect(page.getByRole("button", { name: "打开插件 work-im" })).toHaveCount(0);
  });

  test("surfaces hub TLS-required error on secret sheet without keeping secret in input", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/plugins/secret-tls-error");
    await expect(page.getByText(/TLS/)).toBeVisible();
    const input = page.locator("#plugin-secret-input");
    await input.fill("plain-http-secret");
    await page.getByRole("button", { name: "保存密钥" }).click();
    await expect(page.getByText(/TLS/)).toBeVisible();
    await expect(input).toHaveValue("");
  });

  test("lists Firelink first in the selector and shows hub secret TLS error", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/plugins/hub");
    await expect(page.getByRole("heading", { name: "插件" })).toBeVisible();
    const chips = page.getByRole("button", { name: /Firelink|my-mac|dev-box/ });
    await expect(chips.first()).toHaveText(/Firelink/);

    await page.goto("/dev/frame/plugins/hub-secret-tls");
    await expect(page.getByText(/TLS/)).toBeVisible();
    const hubInput = page.locator("#plugin-secret-input");
    await hubInput.fill("plain-http-secret");
    await page.getByRole("button", { name: "保存密钥" }).click();
    await expect(page.getByText(/TLS/)).toBeVisible();
    await expect(hubInput).toHaveValue("");
  });

  test("approves, denies, reports a lost race, times out, and refetches approvals", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });

    await page.goto("/dev/frame/plugins/approvals");
    await expect(page.getByText(/hello from Fire Keeper/)).toBeVisible();
    await expect(page.getByRole("button", { name: "批准" })).toBeVisible();
    await page.getByRole("button", { name: "收起参数" }).click();
    await expect(page.getByRole("button", { name: "批准" })).toHaveCount(0);
    await page.getByRole("button", { name: "展开参数" }).click();
    await page.getByRole("button", { name: "批准" }).click();
    await expect(page.getByRole("button", { name: "批准" })).toHaveCount(0);

    await page.goto("/dev/frame/plugins/approvals");
    await page.getByRole("button", { name: "拒绝" }).click();
    await expect(page.getByText(/hello from Fire Keeper/)).toHaveCount(0);

    await page.goto("/dev/frame/plugins/approvals-lost");
    await page.getByRole("button", { name: "批准" }).click();
    await expect(page.getByText("已在别的设备上处理")).toBeVisible();

    await page.goto("/dev/frame/plugins/approvals-timeout");
    await expect(page.getByText(/hello from Fire Keeper/)).toBeVisible();
    await expect(page.getByText(/hello from Fire Keeper/)).toHaveCount(0, { timeout: 4000 });

    await page.goto("/dev/frame/plugins/approvals-reconnect");
    await expect(page.getByText(/hello from Fire Keeper/)).toBeVisible({ timeout: 4000 });

    await page.goto("/dev/frame/plugins/approvals-notice");
    await expect(page.getByRole("button", { name: /Firelink 插件 hub-echo 要你批准 1 个操作/ })).toBeVisible();
    await page.getByRole("button", { name: /Firelink 插件 hub-echo 要你批准 1 个操作/ }).click();
    await expect(page.getByText(/hello from Fire Keeper/)).toBeVisible();
  });
});
