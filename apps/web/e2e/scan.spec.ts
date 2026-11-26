import { expect, test, type Browser } from "@playwright/test";

import { COMPARE } from "./baselines";
import { ALLOWED_WORDS, fixtureWords } from "./english";
import { unnamedFocusables } from "./focusables";
import { inspectPage } from "./page-checks";

// The gallery scan (docs/web-ui.md section 7). Every gallery state, at three
// widths (a phone, an unfolded phone, a desktop), light and dark. A state
// fails on: a console error or page error, sideways overflow, siblings
// drawn over each other, text cut off without an ellipsis or clamp, a
// focusable element with no accessible name, or English the user sees
// outside the allowed words (e2e/english.ts). The fixtures' time is fixed
// and the clock does not run, so every state looks the same every time;
// layout D's states are compared with their screenshot baselines where
// there are any (e2e/baselines.ts).

const WIDTHS = [
  { name: "390", width: 390, height: 844 },
  { name: "768", width: 768, height: 1024 },
  { name: "1280", width: 1280, height: 800 },
] as const;
const THEMES = ["light", "dark"] as const;
/** Layout candidates on the main screen; D is the default and has baselines, the others only the checks. */
const VARIANTS = ["D", "A", "B", "C"] as const;
/** The fixtures' "now" (src/dev/fixtures/base.ts): 2026-11-24 14:30 local time. */
const NOW = new Date(2026, 10, 24, 14, 30);

const english = fixtureWords();

/** Every gallery route, read from its list; at a desktop width, where the list is shown. */
async function routes(browser: Browser): Promise<string[]> {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  const page = await context.newPage();
  await page.goto("/dev/gallery");
  const links = page.locator('nav[aria-label="屏幕和状态"] a');
  await links.first().waitFor({ state: "attached" });
  const hrefs = await links.evaluateAll((all) => all.map((a) => a.getAttribute("href") ?? ""));
  await context.close();
  return hrefs;
}

for (const size of WIDTHS) {
  for (const theme of THEMES) {
    test(`gallery at ${size.name} ${theme}`, async ({ browser }) => {
      const list = await routes(browser);
      expect(list.length).toBeGreaterThan(10);
      const context = await browser.newContext({ viewport: { width: size.width, height: size.height }, colorScheme: theme, locale: "zh-CN", deviceScaleFactor: 1 });
      const problems: string[] = [];
      let frames = 0;
      for (const href of list) {
        const [, , , screen = "", state = ""] = href.split("/");
        const variants = screen === "main" ? VARIANTS : (["D"] as const);
        for (const variant of variants) {
          const page = await context.newPage();
          const errors: string[] = [];
          page.on("console", (m) => {
            if (m.type() === "error") errors.push(m.text());
          });
          page.on("pageerror", (e) => errors.push(e.message));
          await page.clock.install({ time: NOW });
          await page.clock.pauseAt(NOW);
          await page.goto(`/dev/frame/${screen}/${state}?theme=${theme}&variant=${variant}`);
          await page.locator("#root > *").first().waitFor();
          await page.evaluate(() => document.fonts.ready);
          const where = `${screen}/${state}${screen === "main" ? ` ${variant}` : ""} @${size.name} ${theme}`;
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
          if (COMPARE && variant === "D") {
            await expect.soft(page).toHaveScreenshot(`${screen}--${state}--${size.name}-${theme}.png`, { fullPage: true });
          }
          await page.close();
          frames++;
        }
      }
      await context.close();
      console.log(`${size.name} ${theme}: ${frames} states; ${COMPARE ? "screenshots compared" : "no baselines here, checks only"}`);
      expect([...new Set(problems)]).toEqual([]);
    });
  }
}
