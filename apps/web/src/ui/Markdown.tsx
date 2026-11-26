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
  p: ({ children }) => <p className="my-2 first:mt-0 last:mb-0">{children}</p>,
  a: ({ href, children }) =>
    href ? (
      <a href={href} target="_blank" rel="noopener noreferrer nofollow" className="text-link underline underline-offset-2">
        {children}
      </a>
    ) : (
      <span>{children}</span>
    ),
  img: ({ src, alt }) => {
    const url = typeof src === "string" ? safeUrl(src) : "";
    const text = alt || url || "图片";
    return url ? (
      <a href={url} target="_blank" rel="noopener noreferrer nofollow" className="text-link underline underline-offset-2">
        {text}
      </a>
    ) : (
      <span>{text}</span>
    );
  },
  h1: ({ children }) => <h3 className="mt-4 mb-2 text-base font-medium">{children}</h3>,
  h2: ({ children }) => <h3 className="mt-4 mb-2 text-base font-medium">{children}</h3>,
  h3: ({ children }) => <h4 className="mt-3 mb-1.5 text-sm font-medium">{children}</h4>,
  h4: ({ children }) => <h5 className="mt-3 mb-1.5 text-sm font-medium">{children}</h5>,
  // oxlint-disable-next-line bonfire/spacing-scale -- 20 px list indent: off the 2.4 scale; moving it changes the layout, so it waits for a decision
  ul: ({ children }) => <ul className="my-2 list-disc pl-5">{children}</ul>,
  // oxlint-disable-next-line bonfire/spacing-scale -- 20 px list indent: off the 2.4 scale; moving it changes the layout, so it waits for a decision
  ol: ({ children }) => <ol className="my-2 list-decimal pl-5">{children}</ol>,
  li: ({ children }) => <li className="my-0.5">{children}</li>,
  blockquote: ({ children }) => <blockquote className="my-2 border-l-2 border-border pl-3 text-secondary">{children}</blockquote>,
  hr: () => <hr className="my-3 border-border" />,
  // A fenced block: the language above it, a copy button, no wrapping (ui-polish U11).
  pre: ({ children }) => {
    const props: { className?: string; children?: ReactNode } = isValidElement(children) ? (children.props as object) : {};
    const code = typeof props.children === "string" ? props.children : "";
    const language = props.className?.replace(/^language-/u, "");
    return (
      <div className="my-2">
        <CodeBlock code={code} caption={language} wrap={false} lines={30} label={language ? `${language} 代码` : "代码"} />
      </div>
    );
  },
  code: ({ className, children }) =>
    className?.startsWith("language-") ? (
      <code>{children}</code>
    ) : (
      <code className="rounded-sm bg-surface-sunken px-1 py-0.5 font-mono text-[0.9em]">{children}</code>
    ),
  table: ({ children }) => (
    <div className="my-2 overflow-x-auto">
      <table className="min-w-full border-collapse text-xs">{children}</table>
    </div>
  ),
  th: ({ children }) => <th className="border border-border bg-surface-sunken px-2 py-1 text-left font-medium">{children}</th>,
  td: ({ children }) => <td className="border border-border px-2 py-1 align-top">{children}</td>,
};

/** An agent's words. Selectable (ui-guidelines 3.7). */
export function Markdown({ children }: { children: string }): ReactNode {
  return (
    <div className="text-sm leading-6 break-words text-text select-text">
      <ReactMarkdown remarkPlugins={[remarkGfm]} skipHtml urlTransform={safeUrl} components={components}>
        {children}
      </ReactMarkdown>
    </div>
  );
}
