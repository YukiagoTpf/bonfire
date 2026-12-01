import type { ReactNode } from "react";

import { lazyComponent } from "./lazyComponent";

function PlainFallback({ children, loading }: { children: string; loading?: boolean }) {
  return (
    <div
      data-loading-chunk={loading ? "markdown" : undefined}
      className="text-md break-words whitespace-pre-wrap text-text select-text"
    >
      {children}
    </div>
  );
}

interface MarkdownProps {
  children: string;
  streaming?: boolean;
}

const markdown = lazyComponent<MarkdownProps>(
  () => import("./StreamingMarkdown").then((m) => ({ default: m.MarkdownContent })),
  ({ children }) => <PlainFallback loading>{children}</PlainFallback>,
  ({ children }) => <PlainFallback>{children}</PlainFallback>,
);

export const preloadMarkdown = markdown.preload;

/**
 * Lazy-loaded wrapper around Markdown (react-markdown + remark-gfm).
 * While the chunk loads — or if loading fails — renders the exact words as
 * inert plain text in the same typography so the page stays readable with no
 * layout jump, no extra spinner, and no error banner (ui-guidelines 5.3, 9.7).
 */
export function LazyMarkdown(props: MarkdownProps): ReactNode {
  const Component = markdown.Component;
  return <Component {...props} />;
}
