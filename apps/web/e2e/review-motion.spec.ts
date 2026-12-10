import { createServer, type Server } from "node:http";
import { existsSync, readFileSync, statSync } from "node:fs";
import { extname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { expect, test } from "@playwright/test";

// Motion gallery, prefers-reduced-motion, side-by-side review index, and
// static sub-path hosting verification of `dist-review/` (npm run build:review).

const REVIEW_DIR = resolve(fileURLToPath(new URL("../dist-review", import.meta.url)));

const MIME: Record<string, string> = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".png": "image/png",
  ".svg": "image/svg+xml",
  ".json": "application/json; charset=utf-8",
  ".woff2": "font/woff2",
};

function cssTimeToMs(raw: string): number {
  const v = raw.trim();
  return Math.round(v.endsWith("ms") ? Number.parseFloat(v) : Number.parseFloat(v) * 1000);
}

/**
 * Plain static file server mounted strictly under `prefix` (e.g. `/nested/ui-review/`).
 * Returns HTTP 404 for any request outside `prefix` or missing file — zero SPA rewrites.
 */
async function startSubpathServer(rootDir: string, prefix: string): Promise<{ server: Server; origin: string; url: string }> {
  const server = createServer((req, res) => {
    const rawUrl = req.url ?? "/";
    const pathname = rawUrl.split("?")[0] ?? "/";
    if (!pathname.startsWith(prefix)) {
      res.writeHead(404, { "Content-Type": "text/plain" });
      res.end("not found");
      return;
    }
    const rel = pathname.slice(prefix.length);
    const target = resolve(rootDir, rel === "" || rel.endsWith("/") ? `${rel}index.html` : rel);
    if (!target.startsWith(rootDir) || !existsSync(target) || !statSync(target).isFile()) {
      res.writeHead(404, { "Content-Type": "text/plain" });
      res.end("not found");
      return;
    }
    const body = readFileSync(target);
    const mime = MIME[extname(target)] ?? "application/octet-stream";
    res.writeHead(200, { "Content-Type": mime });
    res.end(body);
  });
  await new Promise<void>((done) => server.listen(0, "127.0.0.1", () => done()));
  const addr = server.address();
  if (!addr || typeof addr === "string") throw new Error("failed to bind static server");
  const origin = `http://127.0.0.1:${addr.port}`;
  return { server, origin, url: `${origin}${prefix}` };
}

test.describe("Motion showcase and UI review page", () => {
  test("motion showcase renders token section + 14 real motions, scales CSS durations at 0.25x, and replays interactively", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto("/dev/frame/motion/all");

    const ids = [
      "tokens",
      "sheet",
      "pager",
      "sidebar",
      "message-send",
      "streaming",
      "spinner",
      "red-dot",
      "card-stability",
      "notice",
      "space-switch",
      "relay-mark",
      "desktop-sign-in",
      "desktop-success",
      "desktop-sheet",
    ];
    for (const id of ids) {
      await expect(page.locator(`[data-motion-demo="${id}"]`)).toBeVisible();
    }

    const readDurationsMs = async () => {
      const raw = await page.evaluate(() => {
        const style = getComputedStyle(document.documentElement);
        return {
          instant: style.getPropertyValue("--duration-instant"),
          fast: style.getPropertyValue("--duration-fast"),
          base: style.getPropertyValue("--duration-base"),
          slow: style.getPropertyValue("--duration-slow"),
          expressive: style.getPropertyValue("--duration-expressive"),
        };
      });
      return {
        instant: cssTimeToMs(raw.instant),
        fast: cssTimeToMs(raw.fast),
        base: cssTimeToMs(raw.base),
        slow: cssTimeToMs(raw.slow),
        expressive: cssTimeToMs(raw.expressive),
      };
    };

    // Default 1x CSS token values match design-system 5.1.
    expect(await readDurationsMs()).toEqual({ instant: 80, fast: 140, base: 220, slow: 340, expressive: 420 });

    // Switching to 0.25x scales real CSS duration tokens by 4x.
    await page.getByRole("tab", { name: "慢放 0.25×" }).click();
    expect(await readDurationsMs()).toEqual({ instant: 320, fast: 560, base: 880, slow: 1360, expressive: 1680 });
    await page.getByRole("tab", { name: "正常 1×" }).click();

    // Token section demonstrates list appear, fade swap, popup primitives, dialog, and curves.
    const tokensCard = page.locator('[data-motion-demo="tokens"]');
    await expect(tokensCard.getByRole("heading", { name: "动效令牌" })).toBeVisible();
    await expect(tokensCard.locator("[data-motion-appear-list] li")).toHaveCount(2);
    await tokensCard.getByRole("button", { name: "重播：动效令牌" }).click();
    await expect(tokensCard.locator("[data-motion-appear-list] li")).toHaveCount(3);
    await expect(tokensCard.locator("[data-motion-fade-box]")).toContainText("明细视图");

    // OrbitSpinner animates inside Spinner rules & active ChatTimeline stage.
    const spinnerCard = page.locator('[data-motion-demo="spinner"]');
    await expect(spinnerCard.locator("[data-orbit-spinner]").first()).toBeVisible();
    await expect(spinnerCard.locator("[data-orbit-spinner]").first()).toHaveAttribute("data-orbit-animated", "true");
    const hasDrawnPixels = await spinnerCard.locator("[data-orbit-spinner]").first().evaluate((el) => {
      const ctx = (el as HTMLCanvasElement).getContext("2d");
      if (!ctx) return false;
      const data = ctx.getImageData(0, 0, (el as HTMLCanvasElement).width, (el as HTMLCanvasElement).height).data;
      for (let i = 3; i < data.length; i += 4) if ((data[i] ?? 0) > 0) return true;
      return false;
    });
    expect(hasDrawnPixels).toBe(true);

    // Sheet open/close replay opens the real dialog and closes it.
    await page.getByRole("button", { name: "重播：面板开合" }).click();
    await expect(page.getByRole("dialog", { name: "会话设置" })).toBeVisible();
    await expect(page.getByRole("dialog", { name: "会话设置" })).toBeHidden({ timeout: 5_000 });

    // Sidebar replay opens NavSidebar then closes it.
    const sidebarCard = page.locator('[data-motion-demo="sidebar"]');
    await sidebarCard.getByRole("button", { name: "展开", exact: true }).click();
    await expect(sidebarCard.locator("[data-motion-status]")).toHaveText("侧边栏已展开");
    await sidebarCard.getByRole("button", { name: "收起", exact: true }).click();
    await expect(sidebarCard.locator("[data-motion-status]")).toHaveText("侧边栏已收起");

    // Message send replay appends the real user bubble and reply.
    const msgCard = page.locator('[data-motion-demo="message-send"]');
    await page.getByRole("button", { name: "重播：发送消息" }).click();
    await expect(msgCard.getByText("把登录超时改成 2 秒并补回归测试")).toBeVisible();
    await expect(msgCard.getByText("收到，已经交给 acme-api Keeper 处理。")).toBeVisible({ timeout: 5_000 });

    // Space switch & relay mark toggles work on the real SpaceSwitcher component.
    const spaceCard = page.locator('[data-motion-demo="space-switch"]');
    await spaceCard.locator('[data-space-switch="space-work"]').first().click();
    await expect(spaceCard.locator("[data-motion-status]")).toHaveText("当前：公司");

    const relayCard = page.locator('[data-motion-demo="relay-mark"]');
    await expect(relayCard.locator("[data-space-switcher]").getByText("经个人中转")).toHaveCount(2);
    await relayCard.getByRole("button", { name: "切为直连" }).click();
    await expect(relayCard.locator("[data-motion-status]")).toHaveText("直连");
    await expect(relayCard.locator("[data-space-switcher]").getByText("经个人中转")).toHaveCount(0);

    const desktop = page.locator('[data-motion-demo="desktop-success"]');
    await desktop.getByRole("button", { name: "重播：桌面登录 · 已批准" }).click();
    await expect(desktop.getByText("正在申请登录")).toBeVisible();
    await expect(desktop.getByRole("img", { name: "Bonfire 登录二维码" })).toBeVisible();
    await expect(desktop.getByRole("heading", { name: "已登录 Firelink" })).toBeVisible();
    await expect(desktop.locator("[data-desktop-space-enter]")).toHaveText("个人空间");

    await page.getByRole("button", { name: "重播：桌面面板开合" }).click();
    await expect(page.getByRole("dialog", { name: "本机" })).toBeVisible();
    await expect(page.getByRole("dialog", { name: "本机" })).toBeHidden();
  });

  test("prefers-reduced-motion degrades transitions to 120ms opacity while keeping essential Spinner rotating", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto("/dev/frame/motion/all");

    await expect(page.locator("[data-motion-showcase]")).toHaveAttribute("data-motion-effective-reduced", "true");
    await expect(page.getByText(/系统已开启「减弱动态效果」/)).toBeVisible();

    const timings = await page.evaluate(() => {
      const dot = document.querySelector('[data-motion-demo="red-dot"] [data-agents-dot]');
      const spinner = document.querySelector('[data-motion-demo="spinner"] [data-essential-motion]');
      const orbit = document.querySelector('[data-motion-demo="spinner"] [data-orbit-spinner]');
      if (!dot || !spinner || !orbit) return null;
      const dotStyle = getComputedStyle(dot);
      const spinnerStyle = getComputedStyle(spinner);
      const canvas = orbit as HTMLCanvasElement;
      const ctx = canvas.getContext("2d");
      let painted = false;
      if (ctx) {
        const data = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
        for (let i = 3; i < data.length; i += 4) {
          if ((data[i] ?? 0) > 0) {
            painted = true;
            break;
          }
        }
      }
      return {
        dotTransition: dotStyle.transitionDuration,
        spinnerAnim: spinnerStyle.animationDuration,
        spinnerIter: spinnerStyle.animationIterationCount,
        orbitAnimated: orbit.getAttribute("data-orbit-animated"),
        orbitPainted: painted,
      };
    });
    expect(timings).toEqual({
      dotTransition: "0.12s",
      spinnerAnim: "0.8s",
      spinnerIter: "infinite",
      orbitAnimated: "false",
      orbitPainted: true,
    });

    await page.goto("/dev/frame/motion/reduced");
    await expect(page.locator('[data-motion-demo="spinner"] [data-orbit-spinner]').first()).toHaveAttribute("data-orbit-animated", "false");
  });

  test("review index shows 5 curated sections, light/dark toggle, and 402/816/1440 iframes side by side", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 1000 });
    await page.goto("/dev/review");

    for (const id of ["controls", "cards", "pages", "desktop", "motion"]) {
      await expect(page.locator(`[data-review-section="${id}"]`)).toBeVisible();
    }

    const box402 = await page.locator('[data-review-viewport="402"]').boundingBox();
    const box816 = await page.locator('[data-review-viewport="816"]').boundingBox();
    const box1440 = await page.locator('[data-review-viewport="1440"]').boundingBox();
    expect(box402 && box816 && box1440).toBeTruthy();
    // Side by side in one horizontal row, left to right.
    expect(box402!.x).toBeLessThan(box816!.x);
    expect(box816!.x).toBeLessThan(box1440!.x);
    expect(Math.abs(box402!.y - box1440!.y)).toBeLessThan(4);

    // Light -> Dark switch updates both shell and embedded iframes.
    await page.getByRole("tab", { name: "深" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await expect(page.frameLocator('[data-review-frame="402"]').locator("html")).toHaveAttribute("data-theme", "dark");

    // Selecting 「全部动效」 loads the Motion showcase across all 3 side-by-side iframes.
    await page.getByRole("link", { name: /全部动效/ }).click();
    await expect(page.frameLocator('[data-review-frame="402"]').locator("[data-motion-showcase]")).toBeVisible();
    await expect(page.frameLocator('[data-review-frame="1440"]').locator("[data-motion-showcase]")).toBeVisible();
  });

  test("static build:review output (dist-review/) works from a nested sub-path with zero 404s or hub calls", async ({
    page,
  }) => {
    expect(existsSync(join(REVIEW_DIR, "index.html")), "dist-review/index.html must exist").toBe(true);
    const { server, origin, url } = await startSubpathServer(REVIEW_DIR, "/nested/ui-review/");
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    const badResponses: string[] = [];
    const networkUrls: string[] = [];
    page.on("console", (m) => {
      if (m.type() === "error") consoleErrors.push(m.text());
    });
    page.on("pageerror", (e) => pageErrors.push(e.message));
    page.on("request", (req) => {
      const target = req.url();
      if (/^(?:https?|wss?):/u.test(target)) networkUrls.push(target);
    });
    page.on("response", (r) => {
      if (r.status() !== 200) badResponses.push(`${r.status()} ${r.url()}`);
    });

    try {
      await page.setViewportSize({ width: 1600, height: 1000 });
      await page.goto(url);

      // Review index renders with all 3 side-by-side iframes loaded under the sub-path.
      await expect(page.locator("[data-review-index]")).toBeVisible();
      await expect(page.frameLocator('[data-review-frame="402"]').locator("[data-root-list]")).toBeVisible({
        timeout: 10_000,
      });
      await expect(
        page
          .frameLocator('[data-review-frame="816"]')
          .locator('[data-nav-layer="top"] [data-project-screen], [data-nav-layer="top"] [data-root-list]')
          .first(),
      ).toBeVisible({
        timeout: 10_000,
      });
      await expect(
        page.frameLocator('[data-review-frame="1440"]').getByRole("navigation", { name: /Fire Keeper/ }),
      ).toBeVisible({ timeout: 10_000 });

      await page.getByRole("link", { name: "登录 · 等待手机批准" }).click();
      const desktop = page.frameLocator('[data-review-frame="1440"]');
      await expect(desktop.getByRole("img", { name: "Bonfire 登录二维码" })).toBeVisible();
      await expect(desktop.getByRole("timer")).toHaveText(/^[45]:[0-5]\d$/u);
      await desktop.getByRole("button", { name: "本机", exact: true }).click();
      await expect(desktop.getByRole("dialog", { name: "本机" })).toBeVisible();
      await desktop.getByRole("button", { name: "关闭", exact: true }).press("Escape");
      await expect(desktop.getByRole("dialog")).toBeHidden();
      await expect(desktop.getByRole("button", { name: "本机", exact: true })).toBeFocused();
      await expect(desktop.getByRole("img", { name: "Bonfire 登录二维码" })).toBeVisible();

      await page.getByRole("link", { name: "Windows 标题栏", exact: true }).click();
      const add = desktop.getByRole("region", { name: "空间切换" }).getByRole("button", { name: "添加 Firelink…" });
      await add.click();
      await expect(desktop.getByRole("dialog", { name: "添加 Firelink" })).toBeVisible();
      await desktop.getByLabel("Firelink 地址").fill("http://hub.example.com");
      await desktop.getByRole("button", { name: "申请登录", exact: true }).press("Enter");
      await expect(desktop.getByLabel("Firelink 地址")).toHaveAttribute("aria-invalid", "true");
      await desktop.getByRole("button", { name: "关闭", exact: true }).click();
      await expect(desktop.getByRole("dialog")).toBeHidden();
      await expect(add).toBeFocused();

      // Switch to Motion inside the static sub-path build and navigate to full gallery via hash route.
      await page.getByRole("link", { name: /全部动效/ }).click();
      await expect(page.frameLocator('[data-review-frame="402"]').locator('[data-motion-demo="sheet"]')).toBeVisible({
        timeout: 10_000,
      });
      await page.getByRole("link", { name: "完整目录" }).click();
      await expect(page.getByText("Bonfire gallery")).toBeVisible();
      expect(page.url()).toContain("/nested/ui-review/#/");

      // Strictly zero errors, zero non-200s, zero /v1/ hub requests, every browser/iframe network request stayed inside /nested/ui-review/.
      expect(consoleErrors).toEqual([]);
      expect(pageErrors).toEqual([]);
      expect(badResponses).toEqual([]);
      expect(networkUrls.length).toBeGreaterThan(2);
      const outOfScope = networkUrls.filter((u) => {
        const parsed = new URL(u);
        return parsed.origin !== origin || !parsed.pathname.startsWith("/nested/ui-review/") || parsed.pathname.includes("/v1/");
      });
      expect(outOfScope).toEqual([]);
    } finally {
      server.closeAllConnections();
      await new Promise<void>((done) => server.close(() => done()));
    }
  });
});
