import { expect, test } from "@playwright/test";

for (const viewport of [{ width: 402, height: 874 }, { width: 1440, height: 900 }]) {
  test(`compaction responds before completion at ${viewport.width}px`, async ({ page }) => {
    await page.setViewportSize(viewport);
    await page.goto("/dev/frame/session/context-warning");
    const ring = page.getByRole("button", { name: "上下文 84%" });
    const popover = page.locator('[role="dialog"][aria-label="上下文 84%"]');
    const openMs = await ring.evaluate(async (button) => {
      const start = performance.now();
      (button as HTMLButtonElement).click();
      for (let i = 0; i < 12; i++) {
        await new Promise(requestAnimationFrame);
        if (document.querySelector('[role="dialog"] button')) return performance.now() - start;
      }
      return -1;
    });
    expect(openMs).toBeGreaterThanOrEqual(0);
    const action = page.getByRole("button", { name: "压缩上下文", exact: true });
    const progressMs = await action.evaluate(async (button) => {
      const start = performance.now();
      (button as HTMLButtonElement).click();
      for (let i = 0; i < 12; i++) {
        await new Promise(requestAnimationFrame);
        // Logical close and optimistic feedback start before the exit animation ends.
        if (document.querySelector('[data-context-ring][aria-expanded="false"][aria-busy="true"]') &&
          document.querySelector('[data-session-scroller] [data-compaction-status="progress"]')) return performance.now() - start;
      }
      return -1;
    });
    expect(progressMs).toBeGreaterThanOrEqual(0);
    await expect(popover).toBeHidden();
    await expect(page.getByText("已压缩上下文 · 168K → 42K")).toBeVisible();
    await expect(page.getByRole("button", { name: "上下文 21%" })).not.toHaveAttribute("aria-busy", "true");
    console.log(`${viewport.width}px: popup content ${openMs.toFixed(2)} ms, close start + busy ring + timeline ${progressMs.toFixed(2)} ms`);
  });
}

test("the context ring uses a static dashed arc with reduced motion", async ({ page }) => {
  await page.goto("/dev/frame/session/compact-ring?theme=dark");
  const ring = page.getByRole("button", { name: "上下文 90%" });
  const rotating = ring.locator("circle.motion-context-spin");
  const dashed = ring.locator('circle[stroke-dasharray="2 2"]');
  await expect(rotating).toHaveCSS("animation-name", "spin");
  await expect(dashed).toBeHidden();
  await page.emulateMedia({ reducedMotion: "reduce" });
  await expect(rotating).toBeHidden();
  await expect(dashed).toBeVisible();
  await expect(dashed).toHaveCSS("animation-name", "none");
});
