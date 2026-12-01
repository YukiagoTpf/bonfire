import { isValidElement, type ReactNode } from "react";
import ReactMarkdown, { defaultUrlTransform, type Components } from "react-markdown";
import remarkGfm from "remark-gfm";

import { CodeBlock } from "./CodeBlock";

// Agent output is data, never code (docs/redesign.md 13 #9, docs/web-ui.md): no raw HTML (it is
// dropped, not rendered), links only to http(s), mailto and in-page
// anchors, no remote images (they could track the reader; the link is
// shown instead). Tests: src/ui/Markdown.test.tsx.

const SAFE_PROTOCOL = /^(?:https?:|mailto:|#)/iu;

export function safeUrl(url: string): string {
  const cleaned = defaultUrlTransform(url);
  if (!cleaned) return "";
  // Relative paths have no protocol; keep them as text-only links.
  if (!/^[a-z][a-z0-9+.-]*:/iu.test(cleaned) || SAFE_PROTOCOL.test(cleaned)) return cleaned;
  return "";
}

const components: Components = {
  p: ({ children }) => <p className="my-3 first:mt-0 last:mb-0">{children}</p>,
  a: ({ href, children }) =>
    href ? (
      <a href={href} target="_blank" rel="noopener noreferrer nofollow" className="text-link underline decoration-link/40 underline-offset-2 hover:decoration-link">
        {children}
      </a>
    ) : (
      <span>{children}</span>
    ),
  img: ({ src, alt }) => {
    const url = typeof src === "string" ? safeUrl(src) : "";
    const text = alt || url || "图片";
    return url ? (
      <a href={url} target="_blank" rel="noopener noreferrer nofollow" className="text-link underline decoration-link/40 underline-offset-2 hover:decoration-link">
        {text}
      </a>
    ) : (
      <span>{text}</span>
    );
  },
  h1: ({ children }) => <h3 className="mt-6 mb-2 text-lg font-medium first:mt-0">{children}</h3>,
  h2: ({ children }) => <h3 className="mt-6 mb-2 text-lg font-medium first:mt-0">{children}</h3>,
  h3: ({ children }) => <h4 className="mt-4 mb-1.5 text-base font-medium first:mt-0">{children}</h4>,
  h4: ({ children }) => <h5 className="mt-4 mb-1.5 text-base font-medium first:mt-0">{children}</h5>,
  h5: ({ children }) => <h6 className="mt-4 mb-1.5 text-base font-medium first:mt-0">{children}</h6>,
  h6: ({ children }) => <h6 className="mt-4 mb-1.5 text-base font-medium first:mt-0">{children}</h6>,
  ul: ({ children }) => <ul className="my-3 list-disc pl-6 marker:text-tertiary first:mt-0 last:mb-0">{children}</ul>,
  ol: ({ children }) => <ol className="my-3 list-decimal pl-6 marker:text-tertiary first:mt-0 last:mb-0">{children}</ol>,
  li: ({ children }) => <li className="my-1">{children}</li>,
  blockquote: ({ children }) => <blockquote className="my-3 border-l-2 border-border-strong pl-3 text-secondary first:mt-0 last:mb-0">{children}</blockquote>,
  hr: () => <hr className="my-6 border-border" />,
  // A fenced block: header bar with language (or 代码) + copy button, radius 12 (ui-polish U11).
  pre: ({ children }) => {
    const props: { className?: string; children?: ReactNode } = isValidElement(children) ? (children.props as object) : {};
    const code = typeof props.children === "string" ? props.children : "";
    const language = props.className?.replace(/^language-/u, "");
    return (
      <div className="my-4 first:mt-0 last:mb-0">
        <CodeBlock code={code} caption={language || "代码"} wrap={false} lines={30} label={language ? `${language} 代码` : "代码"} />
      </div>
    );
  },
  code: ({ className, children }) =>
    className?.startsWith("language-") ? (
      <code>{children}</code>
    ) : (
      <code className="rounded-xs bg-surface-sunken px-1 py-0.5 font-mono text-[0.9em]">{children}</code>
    ),
  table: ({ children }) => (
    <div className="my-4 overflow-x-auto first:mt-0 last:mb-0">
      <table className="min-w-full border-collapse text-sm">{children}</table>
    </div>
  ),
  th: ({ children }) => <th className="border border-border bg-surface-sunken px-3 py-1.5 text-left font-medium text-secondary">{children}</th>,
  td: ({ children }) => <td className="border border-border px-3 py-1.5 align-top">{children}</td>,
};

export function MarkdownRoot({ children }: { children: ReactNode }): ReactNode {
  return <div className="text-md break-words text-text select-text">{children}</div>;
}

/** An agent's words. Selectable (ui-guidelines 3.7). */
export function Markdown({ children, bare }: { children: string; bare?: boolean }): ReactNode {
  const content = (
    <ReactMarkdown remarkPlugins={[remarkGfm]} skipHtml urlTransform={safeUrl} components={components}>
      {children}
    </ReactMarkdown>
  );
  return bare ? content : <MarkdownRoot>{content}</MarkdownRoot>;
}
