import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { LazyMarkdown, preloadMarkdown } from "./LazyMarkdown";

describe("LazyMarkdown", () => {
  it("renders inert plain text while the markdown chunk loads, avoiding layout jump or raw HTML", () => {
    const html = renderToStaticMarkup(<LazyMarkdown>{'hello <script>alert(1)</script>\n\n**bold**'}</LazyMarkdown>);
    expect(html).toContain("data-loading-chunk");
    expect(html).toContain("hello");
    expect(html).not.toMatch(/<script/iu);
    expect(html).toContain("&lt;script&gt;");
  });

  it("renders full Markdown once the lazy chunk resolves", async () => {
    await preloadMarkdown();
    const html = renderToStaticMarkup(<LazyMarkdown>{'hello <script>alert(1)</script>\n\n**bold**'}</LazyMarkdown>);
    expect(html).not.toContain("data-loading-chunk");
    expect(html).toContain("<strong>bold</strong>");
    expect(html).not.toMatch(/<script/iu);
  });
});
