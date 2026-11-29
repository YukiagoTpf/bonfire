import { expect, test } from "@playwright/test";

test("opens a herdr terminal in mirror mode and gives it back", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => { if (message.type() === "error") errors.push(message.text()); });
  await page.setViewportSize({ width: 402, height: 874 });
  await page.goto("/dev/frame/session/claude");
  const policy = page.locator('meta[http-equiv="Content-Security-Policy"]');
  await expect(policy).toHaveAttribute("content", /(?:^|; )script-src 'self';/u);
  await expect(policy).toHaveAttribute("content", /(?:^|; )connect-src 'self' https: wss:;/u);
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

test("desktop terminal stays inside its session pane and returns to the same draft", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/dev/frame/session/claude");
  const tabs = page.getByRole("tablist", { name: /的标签页/u });
  const selected = tabs.getByRole("tab", { selected: true });
  const tabName = await selected.getAttribute("aria-label");
  const pane = page.locator("[data-pane]");
  await pane.locator("textarea").fill("保留这段草稿");
  await pane.getByRole("button", { name: "打开终端" }).click();
  await expect(tabs).toBeVisible();
  await expect(page.getByRole("navigation", { name: /(?:项目|仓库)和设置/u })).toBeVisible();
  await expect(selected).toHaveAttribute("aria-label", tabName!);
  await expect(pane.getByRole("region", { name: "终端", exact: true })).toBeVisible();
  await pane.getByRole("button", { name: "接管终端" }).click();
  await expect(pane.getByText("接管中", { exact: true })).toBeVisible();
  await expect(pane.getByRole("button", { name: "粘贴", exact: true })).toBeHidden();
  // The browser turns the shortcut into a paste event that xterm takes; headless
  // Chromium on Linux does not always read the system clipboard for it, so send
  // the event itself.
  const input = pane.locator(".xterm-helper-textarea");
  await input.focus();
  await input.evaluate((target) => {
    const data = new DataTransfer();
    data.setData("text/plain", "desktop paste");
    target.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
  });
  await expect(pane.locator(".xterm-rows")).toContainText("desktop paste");
  await page.keyboard.press("Shift+Escape");
  await expect(pane.getByRole("button", { name: "回到会话" })).toBeFocused();
  await pane.getByRole("button", { name: "回到会话" }).click();
  await expect(pane.locator("textarea")).toHaveValue("保留这段草稿");
  await expect(pane.getByRole("button", { name: "打开终端" })).toBeFocused();
  await pane.getByRole("button", { name: "打开终端" }).click();
  await tabs.getByRole("tab", { name: /Smith/u }).click();
  await expect(page.getByRole("region", { name: "终端", exact: true })).toHaveCount(0);
});

test("a narrow viewport with a fine pointer has no on-screen keys", async ({ page }) => {
  await page.setViewportSize({ width: 402, height: 874 });
  expect(await page.evaluate(() => matchMedia("(pointer: fine)").matches)).toBe(true);
  await page.goto("/dev/frame/terminal/control");
  await expect(page.getByText("接管中", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "制表键" })).toBeHidden();
  await expect(page.getByRole("button", { name: "粘贴", exact: true })).toBeHidden();
});

test("a touch phone shows the key bar while driving in the full-screen terminal", async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 402, height: 874 }, hasTouch: true, isMobile: true });
  try {
    const page = await context.newPage();
    await page.goto("/dev/frame/terminal/control");
    expect(await page.evaluate(() => matchMedia("(pointer: coarse)").matches)).toBe(true);
    const dialog = page.getByRole("dialog", { name: "终端", exact: true });
    await expect(dialog.getByRole("button", { name: "制表键" })).toBeVisible();
    await expect(dialog.getByRole("button", { name: "粘贴", exact: true })).toBeVisible();
  } finally {
    await context.close();
  }
});

test("preview gallery links embed the phone and desktop terminal layouts", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 1000 });
  await page.goto("/dev/gallery/terminal/control?width=360");
  const frame = page.frameLocator("iframe");
  await expect(frame.getByRole("dialog", { name: "终端", exact: true })).toBeVisible();
  await page.goto("/dev/gallery/terminal/control?width=1280");
  await expect(frame.locator("[data-pane]").getByRole("region", { name: "终端", exact: true })).toBeVisible();
});

test("terminal chunk load failure shows retry and back actions without blanking the page", async ({ page }) => {
  const pageErrors: string[] = [];
  page.on("pageerror", (error) => pageErrors.push(error.message));
  let failTerminal = true;
  let blockedRequests = 0;
  let retryRequests = 0;
  await page.route(/\/assets\/TerminalPage-[^/]+\.js$/u, async (route) => {
    if (failTerminal) {
      blockedRequests++;
      await route.abort("failed");
      return;
    }
    retryRequests++;
    await route.continue();
  });
  await page.setViewportSize({ width: 402, height: 874 });
  await page.goto("/dev/frame/session/claude");
  await page.getByRole("button", { name: "打开终端", exact: true }).click({ timeout: 8_000 });
  const dialog = page.getByRole("dialog", { name: "终端", exact: true });
  await expect(dialog.getByRole("alert")).toContainText("终端没打开");
  await expect(dialog.getByRole("button", { name: "重试", exact: true })).toBeVisible();
  await expect(dialog.getByRole("button", { name: "回到会话", exact: true })).toBeVisible();
  expect(blockedRequests).toBeGreaterThan(0);
  // Retrying must re-attempt the dynamic import instead of reusing a rejected promise.
  failTerminal = false;
  await dialog.getByRole("button", { name: "重试", exact: true }).click();
  await expect(page.locator(".xterm-rows")).toContainText("go test ./...");
  expect(retryRequests).toBeGreaterThan(0);
  await page.getByRole("button", { name: "回到会话" }).click();
  await expect(page.getByRole("button", { name: "打开终端", exact: true })).toBeVisible();
  expect(pageErrors).toEqual([]);
});
