import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Markdown, safeUrl } from "./Markdown";

// Agent output never runs in the page (docs/web-ui.md): raw HTML is dropped,
// and only http(s), mailto and in-page links survive.

const render = (source: string) => renderToStaticMarkup(<Markdown>{source}</Markdown>);

const ATTACKS: Record<string, string> = {
  script: '<script>alert("x")</script>',
  "img onerror": '<img src=x onerror="alert(1)">',
  "svg onload": '<svg onload="alert(1)"><circle r="4"/></svg>',
  iframe: '<iframe src="https://example.com"></iframe>',
  "javascript: link": "[click](javascript:alert(1))",
  "javascript: autolink in angle brackets": "<javascript:alert(1)>",
  "data: link": "[x](data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)",
  "vbscript: link": "[x](vbscript:msgbox)",
  "javascript: image": "![x](javascript:alert(1))",
  "mixed case scheme": "[x](JaVaScRiPt:alert(1))",
  "entity-encoded scheme": "[x](&#106;avascript:alert(1))",
  "inline html in a paragraph": 'hello <b onclick="alert(1)">bold</b> <a href="javascript:alert(1)">a</a>',
  "html block": '<div onmouseover="alert(1)">\n\n*x*\n\n</div>',
  "style tag": "<style>body{display:none}</style>",
};

describe("Markdown keeps agent output inert", () => {
  for (const [name, source] of Object.entries(ATTACKS)) {
    it(name, () => {
      const html = render(source);
      expect(html).not.toMatch(/<script/iu);
      expect(html).not.toMatch(/<(?:img|svg|iframe|style|object|embed)\b/iu);
      expect(html).not.toMatch(/\son[a-z]+=/iu);
      // The words may show as text; never as a link or a source.
      expect(html).not.toMatch(/(?:href|src|action|formaction)="[^"]*(?:javascript|vbscript|data):/iu);
    });
  }

  it("still renders ordinary Markdown", () => {
    const html = render("**bold** and `code`\n\n| a | b |\n| - | - |\n| 1 | 2 |\n\n[site](https://example.com)");
    expect(html).toContain("<strong>bold</strong>");
    expect(html).toContain("<code");
    expect(html).toContain("<table");
    expect(html).toContain('href="https://example.com"');
    expect(html).toContain('rel="noopener noreferrer nofollow"');
  });

  it("shows an image as a link, not loaded", () => {
    const html = render("![chart](https://example.com/c.png)");
    expect(html).not.toContain("<img");
    expect(html).toContain('href="https://example.com/c.png"');
  });
});

describe("safeUrl", () => {
  it.each([
    ["https://example.com/a?b=1", "https://example.com/a?b=1"],
    ["mailto:me@example.com", "mailto:me@example.com"],
    ["#section", "#section"],
    ["relative/path.md", "relative/path.md"],
    ["javascript:alert(1)", ""],
    ["data:text/html,x", ""],
    ["file:///home/me/x", ""],
  ])("%s → %s", (input, expected) => {
    expect(safeUrl(input)).toBe(expected);
  });
});
