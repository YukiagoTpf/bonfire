import { expect, test, type Page } from "@playwright/test";

// The single-row composer (design-system 6): the field's first line, 「+」, the pills,
// the context ring and send share one centre line (design-system 3.5). Items are
// bottom-aligned so the controls stay on the last line when the text grows.
async function centres(page: Page) {
  const row = page.locator("[data-composer-row]").first();
  await expect(row).toBeVisible();
  return row.evaluate((el) => {
    const mid = (r: DOMRect) => r.top + r.height / 2;
    const field = el.querySelector("textarea")!;
    const style = getComputedStyle(field);
    const fr = field.getBoundingClientRect();
    // Centre of the first text line, not of the box.
    const line = fr.top + parseFloat(style.paddingTop) + parseFloat(style.lineHeight) / 2;
    const controls = [...el.querySelectorAll("button")].filter((b) => b.getBoundingClientRect().height > 0);
    return { line, box: mid(fr), controls: controls.map((b) => ({ name: b.getAttribute("aria-label") ?? b.textContent ?? "", y: mid(b.getBoundingClientRect()) })) };
  });
}

for (const [label, width, height, path] of [
  ["desktop", 1440, 900, "/dev/frame/project/tasks?theme=light"],
  ["phone", 402, 874, "/dev/frame/main/default?theme=light&open=claude:l-login"],
] as const) {
  test(`${label} single-row composer: field text and every control share one centre line`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await page.goto(path);
    const { line, controls } = await centres(page);
    expect(controls.length).toBeGreaterThan(0);
    for (const c of controls) expect.soft(Math.abs(c.y - line), `${c.name} centre vs field line`).toBeLessThanOrEqual(1);
  });
}
