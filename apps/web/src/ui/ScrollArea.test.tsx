import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { ScrollArea } from "./ScrollArea";

describe("ScrollArea", () => {
  it("renders Base UI scroll viewport and toggles optional top/bottom edge fade masks", () => {
    const plain = renderToStaticMarkup(
      <ScrollArea aria-label="日志列表">
        <div>第一行</div>
      </ScrollArea>,
    );
    expect(plain).toContain("第一行");
    expect(plain).toContain('aria-label="日志列表"');
    expect(plain).not.toContain('data-edge-fade="top"');

    const faded = renderToStaticMarkup(
      <ScrollArea edgeFade fadeFrom="bg" orientation="both">
        <div>带渐隐遮罩</div>
      </ScrollArea>,
    );
    expect(faded).toContain('data-edge-fade="top"');
    expect(faded).toContain('data-edge-fade="bottom"');
    expect(faded).toContain("from-bg");
    expect(faded).toContain("group-data-[overflow-y-start]/scroll:opacity-100");
    expect(faded).toContain("group-data-[overflow-y-end]/scroll:opacity-100");
  });
});
