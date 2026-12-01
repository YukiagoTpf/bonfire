import type { Block } from "@/model/types";
import { Disclosure } from "@/ui/Disclosure";
import { ScrollArea } from "@/ui/ScrollArea";

export function RawNotice({ event, payload }: Extract<Block, { kind: "rawNotice" }>) {
  const title = `未识别的事件：${event}`;
  return payload ? (
    <Disclosure summary={<span className="min-w-0 truncate">{title}</span>}>
      <ScrollArea orientation="both" aria-label="事件内容" viewportClassName="max-h-60">
        <pre className="px-2 py-1 font-mono text-xs whitespace-pre text-secondary">{payload}</pre>
      </ScrollArea>
    </Disclosure>
  ) : (
    <p className="truncate text-sm text-secondary">{title}</p>
  );
}
