import { createContext, isValidElement, use, type ReactNode } from "react";
import ReactMarkdown, { defaultUrlTransform, type Components, type ExtraProps } from "react-markdown";
import remarkGfm from "remark-gfm";

import { cn } from "./cn";
import { CodeBlock } from "./CodeBlock";
import { highlightCodeLines } from "./highlight";
import { DoneIcon } from "./icons";

// Agent output is data, never code (docs/redesign.md 13 #9, docs/web-ui.md): no raw HTML (it is
// dropped, not rendered), links only to http(s), mailto and in-page
// anchors, no remote images (they could track the reader; the link is
// shown instead). Tests: src/ui/Markdown.test.tsx.

const SAFE_PROTOCOL = /^(?:https?:|mailto:|#)/iu;
const REMARK_PLUGINS = [remarkGfm];
const DIFF_LANGUAGES = new Set(["diff", "patch"]);
const FENCE_OPEN = /^ {0,3}(`{3,}|~{3,})/u;
const FENCED_FOLD_LINES = 24;

export function safeUrl(url: string): string {
  const cleaned = defaultUrlTransform(url);
  if (!cleaned) return "";
  // Relative paths have no protocol; keep them as text-only links.
  if (!/^[a-z][a-z0-9+.-]*:/iu.test(cleaned) || SAFE_PROTOCOL.test(cleaned)) return cleaned;
  return "";
}

function codeText(node: ReactNode): string {
  if (typeof node === "string") return node;
  if (Array.isArray(node)) return node.map(codeText).join("");
  return "";
}

function isOpenFence(source: string, node: ExtraProps["node"]): boolean {
  const start = node?.position?.start?.offset;
  const end = node?.position?.end?.offset;
  if (start === undefined || end === undefined || end < source.length) return false;
  const raw = source.slice(start, end).replace(/\r?\n$/u, "");
  const lines = raw.split(/\r?\n/u);
  const first = lines[0];
  if (!first) return false;
  const match = FENCE_OPEN.exec(first);
  if (!match?.[1]) return false;
  if (lines.length < 2) return true;
  const fenceChar = match[1][0];
  const minLen = match[1].length;
  const last = lines[lines.length - 1] ?? "";
  const trimmed = last.replace(/^ {0,3}/u, "").replace(/[ \t]+$/u, "");
  return !(trimmed.length >= minLen && [...trimmed].every((c) => c === fenceChar));
}

function renderFence(children: ReactNode, fenceStreaming: boolean): ReactNode {
  const props: { className?: string; children?: ReactNode } = isValidElement(children) ? (children.props as object) : {};
  const rawCode = codeText(props.children);
  const language = props.className?.replace(/^language-/u, "").trim();
  if (language && DIFF_LANGUAGES.has(language.toLowerCase())) {
    return (
      <div className="my-4 first:mt-0 last:mb-0">
        <CodeBlock kind="diff" code={rawCode} caption={language} label={`${language} 改动`} streaming={fenceStreaming} />
      </div>
    );
  }
  const highlighted = language ? highlightCodeLines(rawCode.replace(/\n$/u, ""), language) : null;
  return (
    <div className="my-4 first:mt-0 last:mb-0">
      <CodeBlock
        code={rawCode}
        caption={language || "代码"}
        highlighted={highlighted ?? undefined}
        wrap={false}
        lines={FENCED_FOLD_LINES}
        uncapped
        streaming={fenceStreaming}
        label={language ? `${language} 代码` : "代码"}
      />
    </div>
  );
}

// The document being streamed, if any. Read by one stable `pre` component, so a
// fence that closes keeps its DOM (and its wrap/expand state) instead of remounting.
const StreamingSource = createContext<string | null>(null);

function Fence({ children, node }: { children?: ReactNode } & ExtraProps): ReactNode {
  const source = use(StreamingSource);
  return renderFence(children, source !== null && isOpenFence(source, node));
}

const BASE_COMPONENTS: Components = {
  p: ({ children }) => <p className="my-3 first:mt-0 last:mb-0">{children}</p>,
  a: ({ href, children }) =>
    href ? (
      <a href={href} target="_blank" rel="noopener noreferrer nofollow" className="text-link underline decoration-link/40 hover:decoration-link">
        {children}
      </a>
    ) : (
      <span>{children}</span>
    ),
  img: ({ src, alt }) => {
    const url = typeof src === "string" ? safeUrl(src) : "";
    const text = alt || url || "图片";
    return url ? (
      <a href={url} target="_blank" rel="noopener noreferrer nofollow" className="text-link underline decoration-link/40 hover:decoration-link">
        {text}
      </a>
    ) : (
      <span>{text}</span>
    );
  },
  h1: ({ children }) => <h1 className="mb-2 text-xl font-semibold text-text first:mt-0">{children}</h1>,
  h2: ({ children }) => <h2 className="mb-2 text-lg font-semibold text-text first:mt-0">{children}</h2>,
  h3: ({ children }) => <h3 className="mb-2 text-md font-semibold text-text first:mt-0">{children}</h3>,
  h4: ({ children }) => <h4 className="mb-2 text-md font-semibold text-text first:mt-0">{children}</h4>,
  h5: ({ children }) => <h5 className="mb-2 text-md font-semibold text-secondary first:mt-0">{children}</h5>,
  h6: ({ children }) => <h6 className="mb-2 text-md font-semibold text-secondary first:mt-0">{children}</h6>,
  ul: ({ className, children }) => <ul className={cn("my-3 first:mt-0 last:mb-0", className)}>{children}</ul>,
  ol: ({ className, children }) => <ol className={cn("my-3 first:mt-0 last:mb-0", className)}>{children}</ol>,
  li: ({ className, children }) => <li className={className || undefined}>{children}</li>,
  input: ({ type, checked }) => {
    if (type !== "checkbox") return null;
    return (
      <span
        data-task-check={checked ? "checked" : "unchecked"}
        className="inline-flex size-3.5 shrink-0 items-center justify-center rounded-xs border"
      >
        <input type="checkbox" disabled checked={Boolean(checked)} aria-label={checked ? "已完成" : "未完成"} className="sr-only" />
        {checked ? <DoneIcon aria-hidden className="size-2.5" /> : null}
      </span>
    );
  },
  blockquote: ({ children }) => (
    <blockquote className="my-3 text-secondary not-italic first:mt-0 last:mb-0">{children}</blockquote>
  ),
  hr: () => <hr className="my-6 border-0 border-t border-border" />,
  pre: Fence,
  code: ({ className, children }) =>
    className?.startsWith("language-") ? (
      <code>{children}</code>
    ) : (
      <code className="rounded-sm bg-surface-sunken font-mono text-text">{children}</code>
    ),
  table: ({ children }) => (
    <div className="my-4 overflow-x-auto first:mt-0 last:mb-0">
      <table className="min-w-full border-collapse text-base tabular-nums">{children}</table>
    </div>
  ),
  th: ({ style, children }) => (
    <th style={style} className="border-b border-border-strong px-3 py-1.5 text-left text-sm font-semibold text-secondary">
      {children}
    </th>
  ),
  td: ({ style, children }) => (
    <td style={style} className="border-b border-border px-3 py-1.5 align-top">
      {children}
    </td>
  ),
};

export function MarkdownRoot({ children }: { children: ReactNode }): ReactNode {
  return (
    <div data-prose="" className="text-md min-w-0 break-words text-text select-text">
      {children}
    </div>
  );
}

/** An agent's words. Selectable (ui-guidelines 3.7). */
export function Markdown({ children, streaming = false, bare = false }: { children: string; streaming?: boolean; bare?: boolean }): ReactNode {
  const content = (
    <StreamingSource value={streaming ? children : null}>
      <ReactMarkdown remarkPlugins={REMARK_PLUGINS} skipHtml urlTransform={safeUrl} components={BASE_COMPONENTS}>
        {children}
      </ReactMarkdown>
    </StreamingSource>
  );
  return bare ? content : <MarkdownRoot>{content}</MarkdownRoot>;
}
