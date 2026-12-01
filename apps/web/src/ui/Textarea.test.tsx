import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { computeTextareaHeight, Textarea } from "./Textarea";

describe("Textarea", () => {
  it("renders non-resizable textarea with min-h-20 and optional mono font", () => {
    const html = renderToStaticMarkup(<Textarea mono placeholder="输入多行内容" disabled aria-invalid />);
    expect(html).toContain("<textarea");
    expect(html).toContain("min-h-20");
    expect(html).toContain("resize-none");
    expect(html).toContain("font-mono");
    expect(html).toContain('disabled=""');
    expect(html).toContain('aria-invalid="true"');
  });

  it("computes auto-grow height and clamps cleanly at maxRows", () => {
    const unclamped = computeTextareaHeight({
      scrollHeight: 90,
      lineHeight: 22,
      verticalPadding: 16,
      verticalBorder: 2,
    });
    expect(unclamped).toEqual({ height: 92, overflow: false });

    const withinMax = computeTextareaHeight({
      scrollHeight: 80,
      lineHeight: 22,
      verticalPadding: 16,
      verticalBorder: 2,
      maxRows: 4,
    });
    expect(withinMax).toEqual({ height: 82, overflow: false });

    // 4 rows * 22 + 16 padding + 2 border = 106 px cap
    const exceeded = computeTextareaHeight({
      scrollHeight: 180,
      lineHeight: 22,
      verticalPadding: 16,
      verticalBorder: 2,
      maxRows: 4,
    });
    expect(exceeded).toEqual({ height: 106, overflow: true });
  });
});
