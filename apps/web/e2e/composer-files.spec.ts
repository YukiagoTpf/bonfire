import { expect, test, type Locator } from "@playwright/test";

import { SAMPLE_PNG_BLUE } from "../src/dev/fixtures/base";

test.use({ viewport: { width: 390, height: 844 } });

async function pasteImage(field: Locator, withHtml: boolean): Promise<boolean> {
  return field.evaluate((element, { png, rich }) => {
    const bytes = Uint8Array.from(atob(png.split(",")[1]!), (char) => char.charCodeAt(0));
    const clipboardData = new DataTransfer();
    clipboardData.items.add(new File([bytes], "screenshot.png", { type: "image/png" }));
    if (rich) {
      clipboardData.setData("text/html", "<b>example</b>");
      clipboardData.setData("text/plain", "example");
    }
    return element.dispatchEvent(new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }));
  }, { png: SAMPLE_PNG_BLUE, rich: withHtml });
}

test("pastes a screenshot, blocks Enter during upload, then sends only the attachment", async ({ page }) => {
  await page.clock.install();
  await page.goto("/dev/frame/session/fresh?theme=light");
  const field = page.getByRole("textbox", { name: "发消息" });
  await expect(field).toBeVisible();
  await page.clock.pauseAt(Date.now() + 1_000);
  await field.focus();

  expect(await pasteImage(field, true)).toBe(true);
  await expect(page.getByRole("button", { name: "移除 screenshot.png" })).toHaveCount(0);

  expect(await pasteImage(field, false)).toBe(false);
  const blocked = page.getByRole("button", { name: "文件还在上传" });
  await expect(blocked).toBeDisabled();
  await expect(page.getByText("已添加 1 个文件", { exact: true })).toHaveCount(1);
  await field.fill("草稿");
  await field.press("Enter");
  await expect(field).toHaveValue("草稿");
  await expect(field).toBeFocused();
  await field.fill("");

  // Let canvas encoding finish before advancing the fake transport's upload timer.
  await expect.poll(async () => {
    await page.clock.runFor(350);
    return page.getByRole("button", { name: "发送消息", exact: true }).count();
  }).toBe(1);
  const thumb = page.getByRole("button", { name: "查看 screenshot.png" });
  await thumb.click();
  await expect(page.getByRole("dialog", { name: "screenshot.png" })).toBeVisible();
  await page.getByRole("button", { name: "关闭图片预览" }).click();
  await field.press("Enter");
  await field.press("Enter");
  await page.clock.runFor(200);
  await expect(page.getByRole("button", { name: "移除 screenshot.png" })).toHaveCount(0);
  await expect(page.locator("[data-session-scroller]").getByRole("button", { name: "查看图片 screenshot.png" })).toBeVisible();
  await expect(page.getByRole("textbox", { name: "等这轮结束再发" })).toBeFocused();
});

test("handles file drags over the wide session timeline and prevents drops outside the pane", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/dev/frame/session/fresh?theme=dark");
  const timeline = page.locator("[data-session-scroller]").filter({ visible: true });
  await expect(timeline).toBeVisible();
  const transfer = await page.evaluateHandle(() => {
    const data = new DataTransfer();
    data.items.add(new File(["notes"], "notes.txt", { type: "text/plain" }));
    return data;
  });
  const overlay = page.locator("[data-file-dragging]").filter({ visible: true });
  await timeline.dispatchEvent("dragenter", { dataTransfer: transfer });
  await expect(overlay).toHaveAttribute("data-file-dragging", "true");
  const child = timeline.locator(":scope > div").first();
  await child.dispatchEvent("dragenter", { dataTransfer: transfer });
  await child.dispatchEvent("dragleave", { dataTransfer: transfer });
  await expect(overlay).toHaveAttribute("data-file-dragging", "true");
  await timeline.dispatchEvent("drop", { dataTransfer: transfer });
  await expect(overlay).toHaveAttribute("data-file-dragging", "false");
  const remove = page.getByRole("button", { name: "移除 notes.txt" });
  await expect(remove).toBeVisible();
  await remove.click();
  await expect(page.getByRole("textbox", { name: /给.*的话/ })).toBeFocused();

  expect(await transfer.evaluate((dataTransfer) => window.dispatchEvent(new DragEvent("drop", { dataTransfer, cancelable: true })))).toBe(false);
});

test("explains browser folder drops and labels the queue when attachments cannot steer", async ({ page }) => {
  await page.goto("/dev/frame/session/busy?theme=light");
  const timeline = page.locator("[data-session-scroller]").filter({ hasText: "在量加索引前的基线" });
  const folder = await page.evaluateHandle(() => {
    const data = new DataTransfer();
    data.items.add(new File([], "folder"));
    Object.defineProperty(DataTransferItem.prototype, "webkitGetAsEntry", { value: () => ({ isDirectory: true }) });
    return data;
  });
  await timeline.dispatchEvent("drop", { dataTransfer: folder });
  await expect(page.getByText("浏览器拿不到文件夹路径，可以直接把路径打进来")).toBeVisible();

  const picker = timeline.locator("..").locator("input[type=file]");
  await expect(picker).toHaveAttribute("accept", "image/*");
  await picker.setInputFiles({ name: "shot.png", mimeType: "image/png", buffer: Buffer.from(SAMPLE_PNG_BLUE.split(",")[1]!, "base64") });
  const queue = page.getByRole("button", { name: "带文件，等这轮结束再发" });
  await expect(queue).toBeEnabled();
  const field = page.getByRole("textbox", { name: "带文件，等这轮结束再发" });
  await field.fill("一起看截图");
  await field.press("Alt+Enter");
  await expect(page.getByRole("region", { name: "等这轮结束" }).getByText("一起看截图")).toBeVisible();
  await expect(page.getByRole("button", { name: "移除 shot.png" })).toHaveCount(0);
});

test("shows attachment failures and hover reasons with large text", async ({ page }) => {
  await page.goto("/dev/frame/primitives/composer?theme=dark&text=200");
  const failure = page.getByRole("button", { name: "有文件没传上去" });
  await expect(failure).toBeDisabled();
  await failure.hover();
  await expect(page.getByText("有文件没传上去", { exact: true })).toBeVisible();
  await expect(page.getByText("运行日志.md 没传上去：那台电脑离线了")).toBeVisible();
  await page.getByRole("button", { name: "重新上传 运行日志.md" }).click();
  await expect(page.getByRole("button", { name: "文件还在上传" })).toBeDisabled();
  await page.getByRole("button", { name: "移除 uploading.png" }).click();
  await expect(page.getByRole("textbox", { name: "发消息" })).toBeFocused();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
});
