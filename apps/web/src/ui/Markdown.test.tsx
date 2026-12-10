import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { classifyDiffLines, CodeBlock } from "./CodeBlock";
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

  it("renders headings h1-h6 at semibold weight and task lists as disabled checkboxes", () => {
    const html = render("# H1\n\n## H2\n\n### H3\n\n##### H5\n\n- [x] done\n- [ ] todo");
    expect(html).toContain('<h1 class="mb-2 text-xl font-semibold text-text first:mt-0">H1</h1>');
    expect(html).toContain('<h2 class="mb-2 text-lg font-semibold text-text first:mt-0">H2</h2>');
    expect(html).toContain('<h3 class="mb-2 text-md font-semibold text-text first:mt-0">H3</h3>');
    expect(html).toContain('<h5 class="mb-2 text-md font-semibold text-secondary first:mt-0">H5</h5>');
    expect(html).toContain("task-list-item");
    expect(html).toContain('data-task-check="checked"');
    expect(html).toContain('data-task-check="unchecked"');
    expect(html).toContain('type="checkbox" disabled=""');
    expect(html).toContain('checked=""');
  });

  it("highlights fenced code blocks with lowlight and folds past 24 lines unless streaming", () => {
    const lines = Array.from({ length: 28 }, (_, i) => `const n${i} = ${i};`).join("\n");
    const closed = render(`\`\`\`ts\n${lines}\n\`\`\``);
    expect(closed).toContain('data-hl="keyword"');
    expect(closed).toContain('data-hl="number"');
    expect(closed).toContain("data-code-fade");
    expect(closed).toContain("显示全部 28 行");
    expect(closed).toContain("whitespace-pre");
    expect(closed).toContain('aria-label="自动换行"');

    const unclosedStreaming = renderToStaticMarkup(<Markdown streaming>{`\`\`\`ts\n${lines}`}</Markdown>);
    expect(unclosedStreaming).toContain('data-hl="keyword"');
    expect(unclosedStreaming).not.toContain("显示全部");
    expect(unclosedStreaming).not.toContain("data-code-fade");

    const closedStreaming = renderToStaticMarkup(<Markdown streaming>{`\`\`\`ts\n${lines}\n\`\`\`\n\n后续`}</Markdown>);
    expect(closedStreaming).toContain("显示全部 28 行");
  });

  it("falls back to plain text for unknown languages or missing fence language", () => {
    const unknown = render("```unknownlang\nconst x = 1;\n```");
    expect(unknown).toContain("unknownlang");
    expect(unknown).not.toContain("data-hl=");

    const plain = render("```\nplain line\n```");
    expect(plain).toContain(">代码<");
    expect(plain).not.toContain("data-hl=");
  });

  it("renders diff and patch fences with the diff look, hunk headers, and 320px scroll cap", () => {
    const diffBody = [
      "diff --git a/a.ts b/a.ts",
      "--- a/a.ts",
      "+++ b/a.ts",
      "@@ -1,3 +1,20 @@",
      "-const oldVal = 1;",
      "+const newVal = 2;",
      ...Array.from({ length: 18 }, (_, i) => `+const line${i} = ${i};`),
    ].join("\n");
    const html = render(`\`\`\`diff\n${diffBody}\n\`\`\``);
    expect(html).toContain('data-code-kind="diff"');
    expect(html).toContain("rounded-md");
    expect(html).toContain("@@ -1,3 +1,20 @@");
    expect(html).toContain("max-h-80");
    expect(html).toContain("展开全部");
    expect(html).not.toContain("data-hl=");

    const patchHtml = render("```patch\n@@ -1 +1 @@\n-a\n+b\n```");
    expect(patchHtml).toContain('data-code-kind="diff"');
    expect(patchHtml).toContain("bg-diff-added-bg");
    expect(patchHtml).toContain("bg-diff-removed-bg");
  });
});

describe("classifyDiffLines and CodeBlock diff behavior", () => {
  it("keeps file headers muted outside hunks while marking changes inside hunks", () => {
    const classified = classifyDiffLines([
      "--- a/foo.ts",
      "+++ b/foo.ts",
      "@@ -1,2 +1,2 @@",
      "-old",
      "+new",
      "--- inside hunk",
    ]);
    expect(classified.map((c) => c.kind)).toEqual(["meta", "meta", "hunk", "removed", "added", "removed"]);
  });

  it("treats removed SQL/Lua '-- x' lines in headerless agent diffs as removed rather than headers (rev2 #3)", () => {
    const removedComment = classifyDiffLines(["--- x", "+-- y"]);
    expect(removedComment.map((c) => c.kind)).toEqual(["removed", "added"]);

    const pairNonHeader = classifyDiffLines(["--- x", "+++ y"]);
    expect(pairNonHeader.map((c) => c.kind)).toEqual(["removed", "added"]);

    const gitDiff = classifyDiffLines([
      "diff --git a/q.sql b/q.sql",
      "index 111..222 100644",
      "--- a/q.sql",
      "+++ b/q.sql",
      "@@ -1 +1 @@",
      "--- x",
    ]);
    expect(gitDiff.map((c) => c.kind)).toEqual(["meta", "meta", "meta", "meta", "hunk", "removed"]);
  });

  it("keeps streaming CodeBlock unfolded until streaming ends", () => {
    const longCode = Array.from({ length: 30 }, (_, i) => `line ${i + 1}`).join("\n");
    const live = renderToStaticMarkup(<CodeBlock code={longCode} lines={24} streaming label="代码" />);
    expect(live).not.toContain("显示全部");
    const settled = renderToStaticMarkup(<CodeBlock code={longCode} lines={24} label="代码" />);
    expect(settled).toContain("显示全部 30 行");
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
