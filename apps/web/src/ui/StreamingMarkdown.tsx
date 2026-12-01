import { createContext, memo, useState } from "react";

import { Markdown } from "./Markdown";
import { splitMarkdownBlocks } from "./markdownBlocks";

// TODO: Read this in Markdown's fenced-code renderer and pass it to CodeBlock.streaming
// after CodeBlock exposes that prop.
export const OpenMarkdownFence = createContext(false);

const Block = memo(function Block({ source, open, appear }: { source: string; open: boolean; appear: boolean }) {
  return (
    <div className={appear ? "motion-stream-in" : undefined}>
      <OpenMarkdownFence value={open}>
        <Markdown>{source}</Markdown>
      </OpenMarkdownFence>
    </div>
  );
});

export const StreamingMarkdown = memo(function StreamingMarkdown({ children }: { children: string }) {
  const blocks = splitMarkdownBlocks(children);
  const [initialKeys] = useState(() => new Set(blocks?.map((block) => block.key)));
  if (!blocks?.length) return <Markdown>{children}</Markdown>;

  return (
    <div className="flex min-w-0 flex-col gap-3">
      {blocks.map(({ key, source, open }) => (
        <Block key={key} source={source} open={open} appear={!initialKeys.has(key)} />
      ))}
    </div>
  );
});

/** The lazy chunk's entry point. Completed replies use the original renderer. */
export function MarkdownContent({ children, streaming }: { children: string; streaming?: boolean }) {
  return streaming ? <StreamingMarkdown>{children}</StreamingMarkdown> : <Markdown>{children}</Markdown>;
}
