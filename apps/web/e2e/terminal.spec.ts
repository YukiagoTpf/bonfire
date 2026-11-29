import { expect, test } from "@playwright/test";

test("opens a herdr terminal in mirror mode and gives it back", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => { if (message.type() === "error") errors.push(message.text()); });
  await page.setViewportSize({ width: 402, height: 874 });
  await page.goto("/dev/frame/session/claude");
  const policy = page.locator('meta[http-equiv="Content-Security-Policy"]');
  await expect(policy).toHaveAttribute("content", /(?:^|; )script-src 'self';/u);
  await expect(policy).toHaveAttribute("content", /(?:^|; )connect-src 'self';/u);
  await page.getByRole("button", { name: "打开终端", exact: true }).click({ timeout: 8_000 });
  await expect(page.getByText("镜像", { exact: true })).toBeVisible();
  const grid = page.locator(".xterm-rows");
  await expect(grid).toContainText("go test ./...");
  const input = page.locator(".xterm-helper-textarea");
  await expect(input).toHaveAttribute("readonly", "");
  await page.getByRole("button", { name: "接管终端", exact: true }).click();
  await expect(page.getByText("接管中", { exact: true })).toBeVisible();
  await input.focus();
  await page.keyboard.type("printf ");
  await input.evaluate((target) => {
    const data = new DataTransfer();
    data.setData("text/plain", "hello");
    target.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
  });
  await expect(grid).toContainText("printf hello");
  await page.getByRole("button", { name: "交还终端", exact: true }).click();
  await expect(page.getByText("镜像", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "回到会话" }).click();
  await expect(page.getByRole("button", { name: "打开终端", exact: true })).toBeVisible();
  expect(errors).toEqual([]);
});

test("requires a separate force action and supports the computer handoff", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/dev/frame/terminal/busy");
  await expect(page.getByText("镜像 · 电脑上有程序占着", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "强制接管终端" }).click();
  await expect(page.getByText("接管中", { exact: true })).toBeVisible();
  await page.goto("/dev/frame/session/claude");
  await page.getByRole("button", { name: /的更多操作$/u }).click();
  await page.getByRole("menuitem", { name: "回到电脑" }).click();
  await expect(page.getByText("电脑上已切到这个会话 · 1 个问题交回终端")).toBeVisible();
});

test("runtime sessions have no terminal or computer handoff entry", async ({ page }) => {
  await page.setViewportSize({ width: 402, height: 874 });
  await page.goto("/dev/frame/session/codex");
  await page.getByRole("button", { name: /的更多操作$/u }).click();
  await expect(page.getByRole("button", { name: "打开终端" })).toHaveCount(0);
  await expect(page.getByRole("menuitem", { name: "回到电脑" })).toHaveCount(0);
});
