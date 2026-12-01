import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Separator } from "./Separator";

describe("Separator", () => {
  it("renders horizontal separator by default and vertical separator when requested", () => {
    const h = renderToStaticMarkup(<Separator />);
    expect(h).toContain('role="separator"');
    expect(h).toContain('aria-orientation="horizontal"');
    expect(h).toContain("data-[orientation=horizontal]:h-px");

    const v = renderToStaticMarkup(<Separator orientation="vertical" />);
    expect(v).toContain('role="separator"');
    expect(v).toContain('aria-orientation="vertical"');
    expect(v).toContain("data-[orientation=vertical]:w-px");
  });
});
