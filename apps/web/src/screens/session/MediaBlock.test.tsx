import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { MediaBlock } from "./MediaBlock";

const BLOB = "0123456789abcdef0123456789abcdef";
const URL = `/v1/blobs/${BLOB}?session=m1%2Fnative%2Fclaude%3Aa`;

describe("MediaBlock", () => {
  it("renders raster images with same-origin blob URLs, larger caps and fade for agent output, and keeps user thumbs compact", () => {
    const agentHtml = renderToStaticMarkup(<MediaBlock files={[{ id: BLOB, name: "shot.png", mime: "image/png", size: 4096, url: URL }]} />);
    expect(agentHtml).toContain("<img");
    expect(agentHtml).toContain(URL);
    expect(agentHtml).toContain("max-w-112");
    expect(agentHtml).toContain("max-h-80");
    expect(agentHtml).toContain("motion-fade");

    const userHtml = renderToStaticMarkup(<MediaBlock align="end" files={[{ id: BLOB, name: "shot.png", mime: "image/png", size: 4096, url: URL }]} />);
    expect(userHtml).toContain("max-w-60");
    expect(userHtml).toContain("max-h-40");
    expect(userHtml).not.toContain("motion-fade");
  });

  it("never renders HTML or SVG attachments as HTML/iframe/img and offers safe download instead", () => {
    const html = renderToStaticMarkup(
      <MediaBlock
        files={[
          { id: BLOB, name: "report.html", mime: "text/html", size: 2048, url: URL },
          { id: "svg-1", name: "diagram.svg", mime: "image/svg+xml", size: 1024, url: URL },
        ]}
      />,
    );
    expect(html).not.toContain("<iframe");
    expect(html).not.toContain("<img");
    expect(html).toContain('download="report.html"');
    expect(html).toContain('download="diagram.svg"');
  });

  it("drops unsafe URLs like javascript: or data:text/html", () => {
    const html = renderToStaticMarkup(
      <MediaBlock
        files={[
          { id: "bad1", name: "evil.html", mime: "text/html", url: "javascript:alert(1)" },
          { id: "bad2", name: "evil.png", mime: "image/png", url: "data:text/html;base64,PHNjcmlwdD4=" },
        ]}
      />,
    );
    expect(html).not.toContain("javascript:");
    expect(html).not.toContain("data:text/html");
    expect(html).not.toContain("<img");
  });
});
