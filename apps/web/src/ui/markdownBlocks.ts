import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import { unified } from "unified";

const MAX_SPLIT_BYTES = 64 * 1024;
const parser = unified().use(remarkParse).use(remarkGfm);

interface MarkdownBlock {
  key: string;
  source: string;
  open: boolean;
}

function lineStart(source: string, offset: number): number {
  while (offset > 0 && source[offset - 1] !== "\n" && source[offset - 1] !== "\r") offset--;
  return offset;
}

function isOpenFence(source: string, start: number, end: number): boolean {
  const marker = /^(`{3,}|~{3,})/u.exec(source.slice(start, end))?.[0];
  if (!marker) return false; // An indented code block has no fence.
  const lastLine = lineStart(source, end);
  if (lastLine <= start) return true;
  const closer = /^ {0,3}(`+|~+)[\t ]*$/u.exec(source.slice(lastLine, end))?.[1];
  return !closer || closer[0] !== marker[0] || closer.length < marker.length;
}

/** Null tells the caller to render as one document to retain document-wide Markdown semantics. */
export function splitMarkdownBlocks(input: string): MarkdownBlock[] | null {
  // Skip encoding altogether when the UTF-16 length already exceeds the byte limit.
  if (input.length > MAX_SPLIT_BYTES || new TextEncoder().encode(input).length > MAX_SPLIT_BYTES) return null;
  // The parser's offsets exclude the leading byte order mark, if present.
  const source = input.replace(/^\uFEFF/u, "");
  const { children } = parser.parse(input);
  const containers = [...children];
  for (let node = containers.pop(); node; node = containers.pop()) {
    if (node.type === "definition" || node.type === "footnoteDefinition") return null;
    if (node.type === "list" || node.type === "listItem" || node.type === "blockquote") {
      for (const child of node.children) containers.push(child);
    }
  }

  const blocks: MarkdownBlock[] = [];
  for (const [index, node] of children.entries()) {
    // Markdown uses skipHtml. Avoid leaving a gap for a block it won't render.
    if (node.type === "html") continue;
    const start = node.position?.start.offset;
    const end = node.position?.end.offset;
    if (start === undefined || end === undefined) return null;
    blocks.push({
      key: `${index}:${node.type}`,
      // Preserve indentation before the opening fence when reparsing the slice.
      source: source.slice(lineStart(source, start), end),
      open: index === children.length - 1 && node.type === "code" && isOpenFence(source, start, end),
    });
  }
  return blocks;
}
