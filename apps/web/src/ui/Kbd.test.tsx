import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Kbd, KbdGroup } from "./Kbd";

describe("Kbd", () => {
  it("renders monospaced key caps with min-w-4 centring and KbdGroup", () => {
    const html = renderToStaticMarkup(
      <KbdGroup>
        <Kbd>⌘</Kbd>
        <Kbd>K</Kbd>
      </KbdGroup>,
    );
    expect(html).toContain("<kbd");
    expect(html).toContain("font-mono");
    expect(html).toContain("min-w-4");
    expect(html).toContain("rounded-xs");
    expect(html).toContain("⌘");
    expect(html).toContain("K");
  });
});
