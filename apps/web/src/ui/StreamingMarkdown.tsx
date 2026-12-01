import { createContext, memo, useState } from "react";

import { Markdown, MarkdownRoot } from "./Markdown";
import { splitMarkdownBlocks } from "./markdownBlocks";

// TODO: Read this in Markdown's fenced-code renderer and pass it to CodeBlock.streaming
// after CodeBlock exposes that prop.
export const OpenMarkdownFence = createContext(false);

// The flow wrapper can gain another sibling without reparsing this block.
const Block = memo(function Block({ source, open }: { source: string; open: boolean }) {
  return (
    <OpenMarkdownFence value={open}>
      <Markdown bare>{source}</Markdown>
    </OpenMarkdownFence>
  );
});

export const StreamingMarkdown = memo(function StreamingMarkdown({ children }: { children: string }) {
  const blocks = splitMarkdownBlocks(children);
  const [initialKeys] = useState(() => new Set(blocks?.map((block) => block.key)));
  if (!blocks?.length) return <Markdown>{children}</Markdown>;

  return (
    <MarkdownRoot>
      {blocks.map(({ key, source, open }, index) => (
        <div key={key} className={initialKeys.has(key) ? "contents" : "contents motion-stream-in"}>
          {/* The wrapper has no layout box, but CSS still counts siblings in the DOM. */}
          {index > 0 ? <span hidden /> : null}
          <Block source={source} open={open} />
          {index < blocks.length - 1 ? <span hidden /> : null}
        </div>
      ))}
    </MarkdownRoot>
  );
});

/** The lazy chunk's entry point. Completed replies use the original renderer. */
export function MarkdownContent({ children, streaming }: { children: string; streaming?: boolean }) {
  return streaming ? <StreamingMarkdown>{children}</StreamingMarkdown> : <Markdown>{children}</Markdown>;
}
