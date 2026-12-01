import { describe, expect, it } from "vitest";

import { splitMarkdownBlocks } from "./markdownBlocks";

describe("splitMarkdownBlocks", () => {
  it("uses GFM block boundaries and keeps indentation and line endings", () => {
    const heading = "# 标题";
    const list = "- [x] first\r\n  - nested\r\n- second";
    const table = "| A | B |\r\n| - | - |\r\n| a | b |";
    const code = "  ```ts\r\n  const x = 1;\r\n  ```";
    const source = `\uFEFF${[heading, list, table, code].join("\r\n\r\n")}`;
    expect(splitMarkdownBlocks(source)).toEqual([
      { key: "0:heading", source: heading, open: false },
      { key: "1:list", source: list, open: false },
      { key: "2:table", source: table, open: false },
      { key: "3:code", source: code, open: false },
    ]);
  });

  it("changes only the tail slice when a fence grows or closes", () => {
    const prefix = "First paragraph.\n\n";
    const open = splitMarkdownBlocks(`${prefix}~~~~sh\nprintf '%s' hello\n~~~\n`);
    const closed = splitMarkdownBlocks(`${prefix}~~~~sh\nprintf '%s' hello\n~~~\n~~~~~  `);
    expect(open?.[0]).toEqual(closed?.[0]);
    expect(open?.[1]).toMatchObject({ key: "1:code", open: true });
    expect(closed?.[1]).toMatchObject({ key: "1:code", open: false });
  });

  it.each([
    ["```", true],
    ["```\n    ```", true],
    ["```\r~~~\r", true],
    ["```\n``` with text", true],
    ["```\n ```\t\n", false],
    ["    ```", false],
  ])("recognizes a valid or incomplete fence in %j", (source, open) => {
    expect(splitMarkdownBlocks(source)?.[0]).toMatchObject({ key: "0:code", open });
  });

  it("keeps document-wide references and footnotes together", () => {
    expect(splitMarkdownBlocks("A [link][one].\n\n> [one]: https://example.com")).toBeNull();
    expect(splitMarkdownBlocks("A note.[^one]\n\n[^one]: Some text.")).toBeNull();
  });

  it("skips the split above 64 KiB of UTF-8, including for multibyte text", () => {
    expect(splitMarkdownBlocks("a".repeat(64 * 1024))).toHaveLength(1);
    expect(splitMarkdownBlocks("a".repeat(64 * 1024 + 1))).toBeNull();
    expect(splitMarkdownBlocks("字".repeat(22_000))).toBeNull();
  });
});
