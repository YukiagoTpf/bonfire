import { expect, test, type Page } from "@playwright/test";

import { SAMPLE_PNG_BLUE, SAMPLE_PNG_WARM } from "../../src/dev/fixtures/base";

const PNG_BLUE = Buffer.from(SAMPLE_PNG_BLUE.split(",")[1] ?? "", "base64");
const PNG_WARM = Buffer.from(SAMPLE_PNG_WARM.split(",")[1] ?? "", "base64");

const ANCHORS = [
  "检查带延迟图片和视频的布局稳定性。",
  "第一段结论：已知尺寸图片下方的正文。",
  "第二段结论：无尺寸元数据图片下方的正文。",
  "第三段结论：加载失败图片下方的正文。",
  "第四段结论：视频下方的正文。",
] as const;

type BoxSnapshot = Record<string, { yInList: number; top: number; height: number }>;

async function measureAnchors(page: Page): Promise<BoxSnapshot> {
  return page.evaluate((texts) => {
    const list = document.querySelector("[data-session-scroller] ol");
    if (!list) throw new Error("missing timeline list");
    const listTop = list.getBoundingClientRect().top;
    const out: Record<string, { yInList: number; top: number; height: number }> = {};
    for (const text of texts) {
      const node = [...list.querySelectorAll("p, div")].find(
        (el) => el.childElementCount === 0 && (el.textContent ?? "").trim() === text,
      );
      if (!node) throw new Error(`missing anchor: ${text}`);
      const r = node.getBoundingClientRect();
      out[text] = {
        yInList: Math.round((r.top - listTop) * 100) / 100,
        top: Math.round(r.top * 100) / 100,
        height: Math.round(r.height * 100) / 100,
      };
    }
    return out;
  }, [...ANCHORS]);
}

test.describe("session media layout stability", () => {
  for (const viewport of [
    { name: "phone 416x657", width: 416, height: 657 },
    { name: "tablet 816x616", width: 816, height: 616 },
  ]) {
    test(`content below delayed and failing media does not shift (${viewport.name})`, async ({ page }) => {
      await page.setViewportSize({ width: viewport.width, height: viewport.height });

      let releaseMedia!: () => void;
      const gate = new Promise<void>((resolve) => {
        releaseMedia = resolve;
      });
      let seenRequests = 0;

      await page.route("**/v1/blobs/**", async (route) => {
        seenRequests++;
        await gate;
        const url = route.request().url();
        if (url.includes("44444444444444444444444444444444") || url.includes("55555555555555555555555555555555")) {
          await route.fulfill({ status: 500, contentType: "text/plain", body: "failed" });
          return;
        }
        const body = url.includes("11111111111111111111111111111111") ? PNG_BLUE : PNG_WARM;
        await route.fulfill({ status: 200, contentType: "image/png", body });
      });

      await page.goto("/e2e/flows/app.html?scenario=media-delayed");
      await expect(page.getByText(ANCHORS[0])).toBeVisible();
      await expect(page.getByText(ANCHORS[4])).toBeVisible();

      // Scroll to the top of the timeline like a user reading while media loads.
      await page.locator("[data-session-scroller]").evaluate((el) => {
        el.scrollTop = 0;
      });

      await expect.poll(() => seenRequests).toBeGreaterThanOrEqual(4);

      const before = await measureAnchors(page);

      releaseMedia();

      // Wait for all three valid images to finish loading and the broken image & video to enter error state.
      await expect(page.getByText("图片没加载出来")).toBeVisible();
      await expect(page.getByText("视频没加载出来")).toBeVisible();
      await expect(page.locator("[data-session-scroller] video")).toHaveCount(0);
      await expect
        .poll(() =>
          page.evaluate(() => {
            const imgs = [...document.querySelectorAll<HTMLImageElement>("[data-session-scroller] img")];
            return imgs.length === 3 && imgs.every((img) => img.complete && img.naturalWidth > 0);
          }),
        )
        .toBe(true);

      const after = await measureAnchors(page);

      expect(after).toEqual(before);
    });
  }
});
