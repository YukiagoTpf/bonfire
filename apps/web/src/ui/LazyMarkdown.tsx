import type { ReactNode } from "react";

import { lazyComponent } from "./lazyComponent";

const markdown = lazyComponent<{ children: string }>(
  () => import("./Markdown").then((m) => ({ default: m.Markdown })),
  ({ children }) => (
    <div data-loading-chunk="markdown" className="text-sm leading-6 break-words whitespace-pre-wrap text-text select-text">
      {children}
    </div>
  ),
);

export const preloadMarkdown = markdown.preload;

/**
 * Lazy-loaded wrapper around Markdown (react-markdown + remark-gfm).
 * While the chunk loads, renders the exact words as inert plain text in the
 * same typography so the page stays readable with no layout jump and no extra
 * spinner (ui-guidelines 5.3, 9.7).
 */
export function LazyMarkdown({ children }: { children: string }): ReactNode {
  const Component = markdown.Component;
  return <Component>{children}</Component>;
}
