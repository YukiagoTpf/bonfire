import { expect, test } from "@playwright/test";

import { unnamedFocusables } from "./focusables";
import { inspectLayout, inspectPage } from "./page-checks";

test.use({ launchOptions: {
  ignoreDefaultArgs: ["--hide-scrollbars"],
  args: ["--disable-features=OverlayScrollbar"],
} });

// The scan's checks on pages made to break them, and on one that breaks
// none, so a check that stopped working cannot look green (like the lint's
// reverse tests in lint/rules.test.ts).

test("the checks find each kind of problem", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.setContent(`<!doctype html><html lang="zh-CN"><body style="margin:0">
    <div style="width:600px">比窗口宽</div>
    <div style="display:flex">
      <div style="width:100px;height:20px">一</div>
      <div style="width:100px;height:20px;margin-left:-50px">二</div>
    </div>
    <div style="width:40px;overflow:hidden;white-space:nowrap">一行很长的字被裁掉了</div>
    <button type="button"></button>
    <p>请 retry 一次</p>
  </body></html>`);
  const found = await page.evaluate(inspectPage);
  expect(found.overflow).toBeGreaterThan(0);
  expect(found.overlaps).toHaveLength(1);
  expect(found.clipped).toHaveLength(1);
  expect(found.words.map((w) => w.word)).toEqual(["retry"]);
  expect(await unnamedFocusables(page)).toHaveLength(1);
});

test("the checks pass what is fine", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.setContent(`<!doctype html><html lang="zh-CN"><body style="margin:0">
    <div style="width:80px;overflow:hidden;white-space:nowrap;text-overflow:ellipsis">一行很长的字用省略号截断</div>
    <div style="width:80px;overflow:hidden;display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2">两行以后用省略号截断，后面还有很多很多很多的字</div>
    <svg width="20" height="20" aria-hidden="true"><rect width="20" height="20"/><circle cx="10" cy="10" r="5"/></svg>
    <p style="width:120px">一段字里的 <code style="padding:4px 2px">a.md</code> 和 <code style="padding:4px 2px">b.md</code> 折到下一行也不算叠</p>
    <span style="position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)">screen reader only</span>
    <span data-dev-note>gallery note</span>
    <pre>npm run build</pre>
    <button type="button" aria-label="关闭面板"><svg width="16" height="16" aria-hidden="true"><path d="M0 0h16"/></svg></button>
    <button type="button">发送</button>
  </body></html>`);
  const found = await page.evaluate(inspectPage);
  expect(found).toEqual({ overflow: 0, overlaps: [], clipped: [], words: [] });
  expect(await unnamedFocusables(page)).toEqual([]);
});

test("row alignment checks the full span of titles and leading slots", async ({ page }) => {
  await page.setContent(`<!doctype html>
    <style>[data-row-leading] { display:inline-block; width:16px }</style>
    <div data-list="Explicit">
      <div data-list-row><span data-row-leading></span><span data-row-title>Middle</span></div>
      <div data-list-row style="transform:translateX(-0.375px)"><span data-row-leading></span><span data-row-title>Left</span></div>
      <div data-list-row style="transform:translateX(0.375px)"><span data-row-leading></span><span data-row-title>Right</span></div>
    </div>
    <ul aria-label="Native">
      <li><span data-row-leading></span><span data-row-title>Regular</span>
        <ul><li><span data-row-title>Nested</span></li></ul>
      </li>
      <li style="padding-left:0.5px"><span data-row-leading></span><span data-row-title>At tolerance</span></li>
      <li hidden><span data-row-title>Hidden</span></li>
    </ul>
    <div role="list" aria-label="ARIA">
      <div role="listitem"><span data-row-leading></span><span data-row-title>With slot</span></div>
      <div role="listitem" style="padding-left:16px"><span data-row-title>Missing slot</span></div>
    </div>`);
  expect((await page.evaluate(inspectLayout, false)).alignment).toEqual([
    expect.stringMatching(/^Explicit: title x spans .*Left.*Right/),
    expect.stringMatching(/^ARIA: leading width spans 0.00–16.00px/),
  ]);
});

test.describe("touch scrollbars", () => {
  test.use({ hasTouch: true, viewport: { width: 402, height: 874 } });

  test("finds scrollbar geometry and ignores borders and hidden scrollbars", async ({ page }) => {
    await page.setContent(`<!doctype html>
      <style>
        ::-webkit-scrollbar { width: 8px; height: 8px; }
        .box { width: 100px; height: 40px; border: 2px solid; overflow: auto; }
      </style>
      <div class="box" id="vertical"><div style="height:100px"></div></div>
      <div class="box" id="horizontal"><div style="width:150px"></div></div>
      <div class="box" id="stable" style="scrollbar-gutter:stable"></div>
      <div class="box" id="border"></div>
      <div class="box" id="hidden" style="scrollbar-width:none"><div style="height:100px"></div></div>
      <div class="box" id="clipped" style="overflow:hidden"><div style="height:100px"></div></div>
      <div style="width:6px;height:20px" id="overlay" data-overlay-scrollbar></div>
      <div style="width:6px;height:20px;opacity:0" id="invisible-overlay" data-overlay-scrollbar></div>
    `);
    expect(await page.evaluate(() => matchMedia("(pointer: coarse)").matches)).toBe(true);
    const { scrollbars } = await page.evaluate(inspectLayout, true);
    expect(scrollbars).toEqual([
      "overlay: visible overlay scrollbar",
      "vertical: vertical scrollbar/gutter 8px",
      "horizontal: horizontal scrollbar 8px",
      "stable: vertical scrollbar/gutter 8px",
    ]);
    expect((await page.evaluate(inspectLayout, false)).scrollbars).toEqual([]);
  });
});
