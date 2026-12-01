import { createLowlight } from "lowlight";
import type { ReactNode } from "react";
import bash from "highlight.js/lib/languages/bash";
import c from "highlight.js/lib/languages/c";
import cpp from "highlight.js/lib/languages/cpp";
import csharp from "highlight.js/lib/languages/csharp";
import css from "highlight.js/lib/languages/css";
import diff from "highlight.js/lib/languages/diff";
import dockerfile from "highlight.js/lib/languages/dockerfile";
import go from "highlight.js/lib/languages/go";
import ini from "highlight.js/lib/languages/ini";
import java from "highlight.js/lib/languages/java";
import javascript from "highlight.js/lib/languages/javascript";
import json from "highlight.js/lib/languages/json";
import kotlin from "highlight.js/lib/languages/kotlin";
import lua from "highlight.js/lib/languages/lua";
import makefile from "highlight.js/lib/languages/makefile";
import markdown from "highlight.js/lib/languages/markdown";
import php from "highlight.js/lib/languages/php";
import powershell from "highlight.js/lib/languages/powershell";
import protobuf from "highlight.js/lib/languages/protobuf";
import python from "highlight.js/lib/languages/python";
import ruby from "highlight.js/lib/languages/ruby";
import rust from "highlight.js/lib/languages/rust";
import scss from "highlight.js/lib/languages/scss";
import shell from "highlight.js/lib/languages/shell";
import sql from "highlight.js/lib/languages/sql";
import swift from "highlight.js/lib/languages/swift";
import typescript from "highlight.js/lib/languages/typescript";
import xml from "highlight.js/lib/languages/xml";
import yaml from "highlight.js/lib/languages/yaml";

/** Maximum lines highlighted synchronously; larger blocks fall back to plain text. */
export const MAX_HIGHLIGHT_LINES = 2000;
/** Maximum byte size highlighted synchronously (100 KiB); larger blocks stay plain. */
export const MAX_HIGHLIGHT_BYTES = 100 * 1024;

const MAX_CACHE_ENTRIES = 64;
const MAX_CACHE_CHARS = 32 * 1024;

const highlighter = createLowlight({
  bash,
  c,
  cpp,
  csharp,
  css,
  diff,
  dockerfile,
  go,
  ini,
  java,
  javascript,
  json,
  kotlin,
  lua,
  makefile,
  markdown,
  php,
  powershell,
  protobuf,
  python,
  ruby,
  rust,
  scss,
  shell,
  sql,
  swift,
  typescript,
  xml,
  yaml,
});

highlighter.registerAlias({
  bash: ["sh", "zsh", "shellscript"],
  shell: ["console", "shellsession", "shell-session"],
  powershell: ["pwsh", "ps", "ps1"],
  javascript: ["js", "jsx", "mjs", "cjs"],
  typescript: ["ts", "tsx", "mts", "cts"],
  json: ["jsonc", "json5"],
  yaml: ["yml"],
  ini: ["toml"],
  go: ["golang"],
  rust: ["rs"],
  python: ["py"],
  kotlin: ["kt", "kts"],
  c: ["h"],
  cpp: ["cc", "c++", "h++", "hpp", "hh", "hxx", "cxx"],
  csharp: ["cs", "c#"],
  xml: ["html", "xhtml", "svg"],
  markdown: ["md", "mkdown", "mkd", "mdx"],
  diff: ["patch"],
  dockerfile: ["docker"],
  makefile: ["make", "mk", "mak"],
  protobuf: ["proto"],
  ruby: ["rb"],
});

export type HighlightRole =
  | "keyword"
  | "string"
  | "number"
  | "comment"
  | "function"
  | "type"
  | "variable"
  | "meta"
  | "addition"
  | "deletion";

const SCOPE_ROLE: Record<string, HighlightRole> = {
  keyword: "keyword",
  "template-tag": "keyword",
  "selector-tag": "keyword",
  "variable.language": "keyword",
  string: "string",
  regexp: "string",
  "char.escape": "string",
  code: "string",
  link: "string",
  number: "number",
  literal: "number",
  symbol: "number",
  bullet: "number",
  "variable.constant": "number",
  comment: "comment",
  quote: "comment",
  title: "function",
  "title.function": "function",
  "title.function.invoke": "function",
  function: "function",
  "function.dispatch": "function",
  section: "function",
  type: "type",
  "title.class": "type",
  "title.class.inherited": "type",
  class: "type",
  built_in: "type",
  name: "type",
  attr: "variable",
  attribute: "variable",
  property: "variable",
  variable: "variable",
  "template-variable": "variable",
  params: "variable",
  "selector-attr": "variable",
  "selector-class": "variable",
  "selector-id": "variable",
  "selector-pseudo": "variable",
  meta: "meta",
  "meta.prompt": "meta",
  doctag: "meta",
  addition: "addition",
  deletion: "deletion",
};

type HastRoot = ReturnType<typeof highlighter.highlight>;
type HastContent = HastRoot["children"][number];
type HastElement = Extract<HastContent, { type: "element" }>;
type HastElementContent = HastElement["children"][number];

const utf8 = typeof TextEncoder !== "undefined" ? new TextEncoder() : null;
const lineCache = new Map<string, readonly ReactNode[]>();

/** Normalizes a fence language identifier to a registered lowlight language, or null when unsupported. */
export function normalizeLanguage(raw?: string): string | null {
  if (!raw) return null;
  const cleaned = raw.trim().toLowerCase().replace(/^(?:language|lang)-/u, "");
  if (!cleaned) return null;
  return highlighter.registered(cleaned) ? cleaned : null;
}

/** True when `language` maps to one of the curated syntax grammars. */
export function isHighlightableLanguage(language?: string): boolean {
  return normalizeLanguage(language) !== null;
}

function exceedsLimits(code: string): boolean {
  if (code.length > MAX_HIGHLIGHT_BYTES) return true;
  if (code.length > Math.floor(MAX_HIGHLIGHT_BYTES / 3) && utf8 && utf8.encode(code).length > MAX_HIGHLIGHT_BYTES) {
    return true;
  }
  let lines = 1;
  for (let i = 0; i < code.length; i++) {
    if (code.charCodeAt(i) === 10 && ++lines > MAX_HIGHLIGHT_LINES) return true;
  }
  return false;
}

function scopeFromClasses(classNames: unknown): string {
  if (!Array.isArray(classNames) || classNames.length === 0) return "";
  const first = classNames[0];
  if (typeof first !== "string" || !first.startsWith("hljs-")) return "";
  const parts = [first.slice(5)];
  for (let i = 1; i < classNames.length; i++) {
    const part = classNames[i];
    if (typeof part === "string") parts.push(part.replace(/_+$/u, ""));
  }
  return parts.join(".");
}

function tokenStyle(classNames: unknown): { role?: HighlightRole; style?: "italic" | "strong" } {
  const scope = scopeFromClasses(classNames);
  if (!scope) return {};
  const role = SCOPE_ROLE[scope] ?? SCOPE_ROLE[scope.split(".")[0] ?? ""];
  const style = scope === "emphasis" ? "italic" : scope === "strong" ? "strong" : undefined;
  return { role, style };
}

function splitContentByLine(node: HastElementContent): HastElementContent[][] {
  if (node.type === "text") {
    return node.value.split("\n").map((part) => (part ? [{ type: "text", value: part }] : []));
  }
  if (node.type !== "element") return [[]];
  const merged: HastElementContent[][] = [[]];
  for (const child of node.children) {
    const parts = splitContentByLine(child);
    const head = parts[0];
    if (head && head.length > 0) merged[merged.length - 1]?.push(...head);
    for (let i = 1; i < parts.length; i++) merged.push([...(parts[i] ?? [])]);
  }
  return merged.map((lineChildren) => (lineChildren.length > 0 ? [{ ...node, children: lineChildren } satisfies HastElement] : []));
}

function splitRootByLine(children: readonly HastContent[]): HastElementContent[][] {
  const lines: HastElementContent[][] = [[]];
  for (const child of children) {
    if (child.type === "doctype") continue;
    const parts = splitContentByLine(child);
    const head = parts[0];
    if (head && head.length > 0) lines[lines.length - 1]?.push(...head);
    for (let i = 1; i < parts.length; i++) lines.push([...(parts[i] ?? [])]);
  }
  return lines;
}

function renderNodes(nodes: readonly HastElementContent[], counter: { next: number }): ReactNode[] {
  const out: ReactNode[] = [];
  for (const node of nodes) {
    if (node.type === "text") {
      out.push(node.value);
      continue;
    }
    if (node.type !== "element") continue;
    const children = renderNodes(node.children, counter);
    if (children.length === 0) continue;
    const { role, style } = tokenStyle(node.properties?.className);
    if (!role && !style) {
      out.push(...children);
      continue;
    }
    out.push(
      <span key={counter.next++} data-hl={role} data-hl-style={style}>
        {children}
      </span>,
    );
  }
  return out;
}

function renderLine(nodes: readonly HastElementContent[]): ReactNode {
  if (nodes.length === 0) return null;
  const children = renderNodes(nodes, { next: 0 });
  if (children.length === 0) return null;
  return children.length === 1 ? children[0] : <>{children}</>;
}

function remember(key: string, lines: readonly ReactNode[]): void {
  lineCache.delete(key);
  lineCache.set(key, lines);
  while (lineCache.size > MAX_CACHE_ENTRIES) {
    const oldest = lineCache.keys().next().value;
    if (oldest === undefined) break;
    lineCache.delete(oldest);
  }
}

/**
 * Highlights `code` for `language` into one React node per source line using
 * lowlight without innerHTML. Returns null for unknown languages or blocks
 * exceeding 2,000 lines or 100 KiB so callers render plain text.
 */
export function highlightCodeLines(code: string, language?: string): readonly ReactNode[] | null {
  const lang = normalizeLanguage(language);
  if (!lang || exceedsLimits(code)) return null;
  const cacheable = code.length <= MAX_CACHE_CHARS;
  const cacheKey = cacheable ? `${lang}\0${code}` : "";
  if (cacheable) {
    const cached = lineCache.get(cacheKey);
    if (cached) {
      remember(cacheKey, cached);
      return cached;
    }
  }
  try {
    const tree = highlighter.highlight(lang, code);
    const rawLines = splitRootByLine(tree.children);
    const rendered: ReactNode[] = [];
    for (const nodes of rawLines) rendered.push(renderLine(nodes));
    if (cacheable) remember(cacheKey, rendered);
    return rendered;
  } catch {
    return null;
  }
}
