import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { ScrollArea } from "./ScrollArea";

describe("ScrollArea", () => {
  it("renders Base UI scroll viewport with scroll root and 10-step eased edge fade attribute", () => {
    const plain = renderToStaticMarkup(
      <ScrollArea aria-label="日志列表">
        <div>第一行</div>
      </ScrollArea>,
    );
    expect(plain).toContain("第一行");
    expect(plain).toContain('aria-label="日志列表"');
    expect(plain).toContain('data-scroll-root=""');
    expect(plain).not.toContain('data-edge-fade="eased"');

    const faded = renderToStaticMarkup(
      <ScrollArea edgeFade fadeFrom="bg" orientation="both">
        <div>带渐隐遮罩</div>
      </ScrollArea>,
    );
    expect(faded).toContain('data-edge-fade="eased"');
  });
});
