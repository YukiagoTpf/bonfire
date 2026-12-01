import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { highlightCodeLines, isHighlightableLanguage, MAX_HIGHLIGHT_BYTES, MAX_HIGHLIGHT_LINES, normalizeLanguage } from "./highlight";

const renderLines = (code: string, language?: string) => {
  const lines = highlightCodeLines(code, language);
  if (!lines) return null;
  return lines.map((line) => renderToStaticMarkup(<>{line}</>));
};

describe("highlightCodeLines", () => {
  it.each([
    ["bash", "bash"],
    ["sh", "sh"],
    ["zsh", "zsh"],
    ["shell", "shell"],
    ["powershell", "powershell"],
    ["pwsh", "pwsh"],
    ["js", "js"],
    ["jsx", "jsx"],
    ["ts", "ts"],
    ["tsx", "tsx"],
    ["json", "json"],
    ["yaml", "yaml"],
    ["yml", "yml"],
    ["toml", "toml"],
    ["ini", "ini"],
    ["go", "go"],
    ["rust", "rust"],
    ["rs", "rs"],
    ["python", "python"],
    ["py", "py"],
    ["swift", "swift"],
    ["kotlin", "kotlin"],
    ["java", "java"],
    ["c", "c"],
    ["cpp", "cpp"],
    ["c++", "c++"],
    ["csharp", "csharp"],
    ["cs", "cs"],
    ["sql", "sql"],
    ["html", "html"],
    ["xml", "xml"],
    ["css", "css"],
    ["scss", "scss"],
    ["markdown", "markdown"],
    ["md", "md"],
    ["diff", "diff"],
    ["patch", "patch"],
    ["dockerfile", "dockerfile"],
    ["docker", "docker"],
    ["makefile", "makefile"],
    ["proto", "proto"],
    ["protobuf", "protobuf"],
    ["lua", "lua"],
    ["ruby", "ruby"],
    ["php", "php"],
  ])("recognizes curated language or alias %s", (input) => {
    expect(isHighlightableLanguage(input)).toBe(true);
    expect(normalizeLanguage(`language-${input.toUpperCase()}`)).toBe(input);
  });

  it("returns null for unknown languages and plain text aliases", () => {
    expect(highlightCodeLines("const a = 1;", undefined)).toBeNull();
    expect(highlightCodeLines("const a = 1;", "")).toBeNull();
    expect(highlightCodeLines("const a = 1;", "unknown-lang")).toBeNull();
    expect(highlightCodeLines("const a = 1;", "plaintext")).toBeNull();
    expect(highlightCodeLines("const a = 1;", "txt")).toBeNull();
  });

  it("maps syntax scopes to Bonfire token roles without innerHTML", () => {
    const lines = renderLines(
      '/* block\n   comment */\nconst count: number = 42;\nfunction greet(name: string) { return "hi"; }',
      "ts",
    );
    expect(lines).not.toBeNull();
    expect(lines).toHaveLength(4);
    expect(lines?.[0]).toContain('data-hl="comment"');
    expect(lines?.[1]).toContain('data-hl="comment"');
    expect(lines?.[2]).toContain('data-hl="keyword"');
    expect(lines?.[2]).toContain('data-hl="type"');
    expect(lines?.[2]).toContain('data-hl="number"');
    expect(lines?.[3]).toContain('data-hl="function"');
    expect(lines?.[3]).toContain('data-hl="string"');
  });

  it("preserves exact line count across blank lines and multi-line tokens", () => {
    const lines = renderLines("const s = `a\n\nb`;\n\nreturn s;", "ts");
    expect(lines).toHaveLength(5);
    expect(lines?.[1]).toBe("");
    expect(lines?.[3]).toBe("");
    expect(lines?.[4]).toContain("return");
  });

  it("escapes embedded HTML characters safely", () => {
    const lines = renderLines('<script>alert("xss")</script>', "html");
    expect(lines).toHaveLength(1);
    expect(lines?.[0]).not.toContain("<script>");
    expect(lines?.[0]).toContain("&lt;");
  });

  it("falls back to plain text past 2,000 lines", () => {
    const tooMany = Array.from({ length: MAX_HIGHLIGHT_LINES + 1 }, (_, i) => `const x${i} = ${i};`).join("\n");
    expect(highlightCodeLines(tooMany, "ts")).toBeNull();

    const atLimit = Array.from({ length: MAX_HIGHLIGHT_LINES }, (_, i) => `const x${i} = ${i};`).join("\n");
    const lines = highlightCodeLines(atLimit, "ts");
    expect(lines).toHaveLength(MAX_HIGHLIGHT_LINES);
  });

  it("falls back to plain text past 100 KiB (ASCII and multibyte UTF-8)", () => {
    const asciiTooBig = "a".repeat(MAX_HIGHLIGHT_BYTES + 1);
    expect(highlightCodeLines(asciiTooBig, "ts")).toBeNull();

    const cjkTooBig = `// ${"中文".repeat(20_000)}`;
    expect(highlightCodeLines(cjkTooBig, "ts")).toBeNull();
  });
});
