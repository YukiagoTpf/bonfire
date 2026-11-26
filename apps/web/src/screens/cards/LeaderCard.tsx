import type { LeaderCardData } from "@/model/cards";
import { Card } from "@/ui/Card";

import { StateText } from "./StateText";

/**
 * A Leader's brief (docs/layout.md 11.2), always three lines so the cards
 * line up: emoji and goal; what it is on (「结果：…」 once it is out);
 * 「● 工作中 · 25 分钟」, the time never cut (ui-guidelines 7.8). No Worker
 * counts: the user leaves Workers to their Leader. Colour only on the dot.
 * A Leader that waits is shown with WaitingCard instead. Changes of state
 * change the words in place; nothing moves.
 */
export function LeaderCard({ data, selected = false, onOpen }: { data: LeaderCardData; selected?: boolean; onOpen: () => void }) {
  return (
    <Card selected={selected} onOpen={onOpen} label={`${data.title}，${data.state.text}`}>
      <div className="flex flex-col gap-1">
        <p className="flex min-w-0 items-center gap-2 text-base font-medium text-text">
          {data.emoji ? (
            <span aria-hidden className="shrink-0">
              {data.emoji}
            </span>
          ) : null}
          <span className="truncate @max-3xs:line-clamp-2 @max-3xs:whitespace-normal">{data.title}</span>
        </p>
        <p className="truncate text-sm text-secondary @max-3xs:line-clamp-2 @max-3xs:whitespace-normal">{data.now}</p>
        <StateText state={data.state} />
      </div>
    </Card>
  );
}
