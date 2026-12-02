import { expect, test, type Page } from "@playwright/test";

// Simulate an Android WebView horizontal finger swipe across a surface point.
async function touchSwipeX(page: Page, x: number, y: number, deltaX: number) {
  const client = await page.context().newCDPSession(page);
  const steps = 10;
  await client.send("Input.dispatchTouchEvent", {
    type: "touchStart",
    touchPoints: [{ x, y, radiusX: 6, radiusY: 6, force: 1, id: 1 }],
  });
  for (let i = 1; i <= steps; i++) {
    await client.send("Input.dispatchTouchEvent", {
      type: "touchMove",
      touchPoints: [{ x: Math.round(x + (deltaX * i) / steps), y, radiusX: 6, radiusY: 6, force: 1, id: 1 }],
    });
  }
  await client.send("Input.dispatchTouchEvent", {
    type: "touchEnd",
    touchPoints: [],
  });
  await client.detach();
}

test.describe("Kanban board responsive scrolling and touch WebView behavior", () => {
  test.use({ hasTouch: true, isMobile: true });

  test("Fold 816px wide pane opens on waiting column, shows counts inline, and scrolls horizontally on finger swipe", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 816, height: 616 });
    await page.goto("/dev/frame/board/main?theme=light");

    const columns = page.locator("[data-board-columns]");
    await expect(columns).toBeVisible();

    // Waiting card sits in 待审 (col 2), so initial load must scroll 待审 into view inside the 527px Fold right pane.
    const reviewCol = page.locator('[data-board-column="review"]');
    await expect(reviewCol).toBeInViewport();
    const metrics = await columns.evaluate((el) => {
      const cardBtn = el.querySelector('[data-board-card] button')!;
      const colBody = el.querySelector('[data-board-column="review"] .overflow-y-auto')!;
      const navStack = el.closest("[data-nav-stack]")!;
      return {
        scrollLeft: el.scrollLeft,
        scrollWidth: el.scrollWidth,
        clientWidth: el.clientWidth,
        overflowX: getComputedStyle(el).overflowX,
        navTouchAction: getComputedStyle(navStack).touchAction,
        colBodyTouchAction: getComputedStyle(colBody).touchAction,
        cardTouchAction: getComputedStyle(cardBtn).touchAction,
        draggable: el.querySelector('[data-board-card]')?.getAttribute("draggable"),
      };
    });

    expect(metrics.overflowX).toBe("auto");
    expect(metrics.scrollWidth).toBeGreaterThan(metrics.clientWidth);
    expect(metrics.scrollLeft).toBeGreaterThan(0);
    // Neither NavStack nor inner column scroller may strip pan-x from touch gestures.
    expect(metrics.navTouchAction).not.toBe("pan-y");
    expect(metrics.colBodyTouchAction === "manipulation" || metrics.colBodyTouchAction.includes("pan-x")).toBe(true);
    expect(metrics.cardTouchAction).not.toBe("pan-y");
    expect(metrics.draggable).toBeNull();

    // Every column header renders its count beside the heading so even partially visible columns show it.
    await expect(page.locator('[data-board-column="working"] h2').locator("..")).toContainText("进行中1");

    // Swipe finger right starting directly over a card body to scroll back to column 0 (待处理).
    const box = await reviewCol.locator(".overflow-y-auto").boundingBox();
    expect(box).not.toBeNull();
    const midY = Math.round(box!.y + box!.height * 0.45);
    const startX = Math.round(box!.x + box!.width * 0.5);
    await touchSwipeX(page, startX, midY, 450);
    await page.waitForTimeout(150);

    const afterSwipeLeft = await columns.evaluate((el) => el.scrollLeft);
    expect(afterSwipeLeft).toBeLessThan(metrics.scrollLeft);

    // Swipe finger left to scroll to later columns (完成 / 没分列).
    const afterColBox = await columns.boundingBox();
    await touchSwipeX(page, Math.round(afterColBox!.x + afterColBox!.width * 0.7), midY, -550);
    await page.waitForTimeout(150);
    const afterSwipeRight = await columns.evaluate((el) => el.scrollLeft);
    expect(afterSwipeRight).toBeGreaterThan(afterSwipeLeft);
  });

  test("Phone 402px opens on first waiting tab and renders board cards", async ({ page }) => {
    await page.setViewportSize({ width: 402, height: 874 });
    await page.goto("/dev/frame/board/phone?theme=light");

    const selectedTab = page.getByRole("tab", { selected: true });
    await expect(selectedTab).toContainText("待审");
    await expect(page.locator('[data-board-column="review"] [data-board-card="m-1/plugin:plaza/codex:preview"]')).toBeVisible();
  });
});
