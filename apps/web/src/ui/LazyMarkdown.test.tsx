import { renderToReadableStream, renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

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

  it("uses separate Markdown blocks only while streaming", async () => {
    await preloadMarkdown();
    const source = "First paragraph.\n\n**Second paragraph.**";
    const streaming = renderToStaticMarkup(<LazyMarkdown streaming>{source}</LazyMarkdown>);
    const finished = renderToStaticMarkup(<LazyMarkdown streaming={false}>{source}</LazyMarkdown>);
    expect(streaming.match(/class="contents"/gu)).toHaveLength(2);
    expect(streaming.match(/select-text/gu)).toHaveLength(1);
    expect(finished).toBe(renderToStaticMarkup(<LazyMarkdown>{source}</LazyMarkdown>));
    expect(finished).not.toContain('class="contents"');
  });

  it("keeps showing inert plain text with no error UI when the markdown chunk fails to load", async () => {
    vi.resetModules();
    vi.doMock("./Markdown", () => {
      throw new Error("chunk 404");
    });
    try {
      const { LazyMarkdown: FreshLazyMarkdown } = await import("./LazyMarkdown");
      const stream = await renderToReadableStream(
        <FreshLazyMarkdown>{'hello <script>alert(1)</script>\n\n**bold**'}</FreshLazyMarkdown>,
      );
      await stream.allReady;
      const html = await new Response(stream).text();
      expect(html).toContain("hello");
      expect(html).toContain("&lt;script&gt;");
      expect(html).not.toMatch(/<script/iu);
      expect(html).not.toContain("data-loading-chunk");
      expect(html).not.toContain('role="alert"');
    } finally {
      vi.doUnmock("./Markdown");
      vi.resetModules();
    }
  });
});
