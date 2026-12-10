import { chromium, expect, test, type Browser, type Page } from "@playwright/test";

import { COMPARE } from "./baselines";
import { ALLOWED_WORDS, fixtureWords } from "./english";
import { unnamedFocusables } from "./focusables";
import { inspectLayout, inspectPage } from "./page-checks";

// The gallery scan (docs/web-ui.md section 7). Every gallery state, at the
// device preview's sizes (a phone, a Fold's cover, a Fold unfolded, two
// desktops), light and dark. The main screen and the session states pick
// their form by the width (docs/layout.md section 12): layout H on the
// first three, layout I on the desktops. A state fails on: a console error
// or page error, sideways overflow, siblings drawn over each other, text
// cut off without an ellipsis or clamp, a focusable element with no
// accessible name, or English the user sees outside the allowed words
// (e2e/english.ts). The fixtures' time is fixed and the clock does not
// run, so every state looks the same every time; states are compared
// with their screenshot baselines where there are any (e2e/baselines.ts).

const SIZES = [
  { name: "402x874", width: 402, height: 874 },
  { name: "416x657", width: 416, height: 657 },
  { name: "816x616", width: 816, height: 616 },
  { name: "1440x900", width: 1440, height: 900 },
  { name: "1920x1080", width: 1920, height: 1080 },
] as const;
const THEMES = ["light", "dark"] as const;
/** The fixtures' "now" (src/dev/fixtures/base.ts): 2026-11-24 14:30 local time. */
const NOW = new Date(2026, 10, 24, 14, 30);

// Existing alignment defects from the design-system 3.5 rollout. Only
// these route/width pairs are report-only; remove entries as rows align.
const ALL_BASELINE_WIDTHS = [402, 416, 816, 1440, 1920];
const ALIGNMENT_REPORT_ONLY: Record<string, readonly number[]> = {
  "board/main": [816, 1440, 1920],
  "main/android-parity": [402, 416, 1440, 1920],
  "motion/all": ALL_BASELINE_WIDTHS,
  "motion/reduced": ALL_BASELINE_WIDTHS,
  "primitives/agent": ALL_BASELINE_WIDTHS,
  "primitives/rows": ALL_BASELINE_WIDTHS,
  "primitives/surfaces": ALL_BASELINE_WIDTHS,
  "session/headless-failed-ended": [1440, 1920],
  "session/headless-moved-from": [1440, 1920],
  "session/port-chips": [816, 1440, 1920],
  "session/worktree-ask": [1440, 1920],
  "session/worktree-delete-confirm": [1440, 1920],
};

const english = fixtureWords();

/** Every gallery route, read from its list; at a desktop width, where the list is shown. */
async function routes(browser: Browser, baseURL: string | undefined): Promise<string[]> {
  const context = await browser.newContext({ baseURL, viewport: { width: 1280, height: 800 } });
  const page = await context.newPage();
  await page.goto("/dev/gallery");
  const links = page.locator('nav[aria-label="屏幕和状态"] a');
  await links.first().waitFor({ state: "attached" });
  const hrefs = await links.evaluateAll((all) => all.map((a) => a.getAttribute("href") ?? ""));
  await context.close();
  return hrefs;
}

async function showFrame(page: Page, screen: string, state: string, theme: string) {
  // Terminal fixtures need the emulator's asynchronous paint and write timers.
  if (screen !== "terminal") {
    await page.clock.install({ time: NOW });
    await page.clock.pauseAt(NOW);
  }
  await page.goto(`/dev/frame/${screen}/${state}?theme=${theme}`);
  const ready = screen === "terminal" ? "[data-terminal-frame=ready]" : "#root > *";
  await page.locator(ready).first().waitFor({ timeout: 10_000 });
  await expect(page.locator("[data-loading-chunk]")).toHaveCount(0, { timeout: 10_000 });
  await page.evaluate(() => document.fonts.ready);
  // Finish image loads and their ResizeObserver layout before measuring.
  for (let i = 0; i < 20; i++) {
    const loaded = await page.evaluate(() => [...document.images].every((img) => img.complete || img.loading === "lazy"));
    if (loaded) break;
    await page.waitForTimeout(100);
  }
  await page.waitForTimeout(150);
}

function checkAlignment(problems: string[], findings: string[], route: string, width: number, where: string) {
  const reportOnly = ALIGNMENT_REPORT_ONLY[route]?.includes(width);
  for (const finding of findings) {
    const message = `${where}: alignment: ${finding}`;
    if (reportOnly) console.log(`Report only: ${message}`);
    else problems.push(message);
  }
}

for (const size of SIZES) {
  for (const theme of THEMES) {
    test(`gallery at ${size.name} ${theme}`, async ({ browser, baseURL }) => {
      const list = await routes(browser, baseURL);
      expect(list.length).toBeGreaterThan(10);
      const options = { viewport: { width: size.width, height: size.height }, colorScheme: theme, locale: "zh-CN", deviceScaleFactor: 1 };
      const context = await browser.newContext(options);
      // Clock installs its shim in the context. The emulator's async
      // paint and write timers need a separate context with a live clock.
      const terminalContext = await browser.newContext(options);
      const problems: string[] = [];
      let frames = 0;
      for (const href of list) {
        const [, , , screen = "", state = ""] = href.split("/");
        const page = await (screen === "terminal" ? terminalContext : context).newPage();
        const errors: string[] = [];
        page.on("console", (m) => {
          if (m.type() === "error") errors.push(m.text());
        });
        page.on("pageerror", (e) => errors.push(e.message));
        await showFrame(page, screen, state, theme);
        const where = `${screen}/${state} @${size.name} ${theme}`;
        const found = await page.evaluate(inspectPage);
        for (const e of errors) problems.push(`${where}: console: ${e}`);
        if (found.overflow > 0) problems.push(`${where}: ${found.overflow}px wider than the window`);
        for (const o of found.overlaps) problems.push(`${where}: overlap: ${o}`);
        for (const c of found.clipped) problems.push(`${where}: clipped: ${c}`);
        for (const w of found.words) {
          const word = w.word.toLowerCase();
          if (!ALLOWED_WORDS.has(word) && !english.has(word)) problems.push(`${where}: English "${w.word}" in 「${w.text}」`);
        }
        for (const f of await unnamedFocusables(page)) problems.push(`${where}: focusable without a name: ${f}`);
        if (size.width >= 1100) {
          checkAlignment(problems, (await page.evaluate(inspectLayout, false)).alignment, `${screen}/${state}`, size.width, where);
        }
        if (COMPARE) {
          await expect.soft(page).toHaveScreenshot(`${screen}--${state}--${size.name}-${theme}.png`, { fullPage: true });
        }
        await page.close();
        frames++;
      }
      await context.close();
      await terminalContext.close();
      console.log(`${size.name} ${theme}: ${frames} states; ${COMPARE ? "screenshots compared" : "no baselines here, checks only"}`);
      expect([...new Set(problems)]).toEqual([]);
    });
  }
}

test.describe("coarse-pointer layout", () => {
  // Headless Chromium hides scrollbars and macOS may use overlays that
  // reserve no space. Measure classic scrollbar geometry in a separate pass
  // so the screenshot context keeps its existing input and scroll settings.
  for (const size of SIZES.filter(({ width }) => width < 1100)) {
    for (const theme of THEMES) {
      test(`gallery at ${size.name} ${theme}`, async ({ baseURL }) => {
        const browser = await chromium.launch({
          ignoreDefaultArgs: ["--hide-scrollbars"],
          args: ["--disable-features=OverlayScrollbar"],
        });
        try {
          const list = await routes(browser, baseURL);
          expect(list.length).toBeGreaterThan(10);
          const options = {
            baseURL,
            viewport: { width: size.width, height: size.height },
            colorScheme: theme,
            hasTouch: true,
            locale: "zh-CN",
            deviceScaleFactor: 1,
          };
          const context = await browser.newContext(options);
          const terminalContext = await browser.newContext(options);
          const problems: string[] = [];
          for (const href of list) {
            const [, , , screen = "", state = ""] = href.split("/");
            const page = await (screen === "terminal" ? terminalContext : context).newPage();
            await showFrame(page, screen, state, theme);
            expect(await page.evaluate(() => matchMedia("(pointer: coarse)").matches)).toBe(true);
            const where = `${screen}/${state} @${size.name} ${theme}`;
            const { alignment, scrollbars } = await page.evaluate(inspectLayout, true);
            checkAlignment(problems, alignment, `${screen}/${state}`, size.width, where);
            for (const scrollbar of scrollbars) problems.push(`${where}: ${scrollbar}`);
            await page.close();
          }
          console.log(`${size.name} ${theme}: ${list.length} coarse-pointer states checked`);
          expect([...new Set(problems)]).toEqual([]);
        } finally {
          await browser.close();
        }
      });
    }
  }
});
