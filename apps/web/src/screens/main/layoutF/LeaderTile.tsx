import { useHub } from "@/model/hub";
import { leaderStatus } from "@/model/leaderStatus";
import { lastWords, sessionName } from "@/model/selectors";
import type { SessionView } from "@/model/types";
import { ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { Card } from "@/ui/Card";
import { StateLabel } from "@/ui/StatusDot";

import { LeaderStatusLine } from "../../cards/LeaderStatusLine";

/**
 * A running Leader as a card (Fold's right column, a project's page):
 * emoji and goal; what it is on, or 「Leader 求助：…」 while it waits; then
 * its state in words and its numbers (to-dos, lines, Workers, time), the
 * numbers never cut (ui-guidelines 7.8). Answers live with 等你, so this
 * card only opens the Leader (0.4).
 */
export function LeaderTile({ leader, selected = false, onOpen }: { leader: SessionView; selected?: boolean; onOpen: () => void }) {
  const hub = useHub();
  const status = leaderStatus(leader, hub.now);
  const waiting = leader.attention === "waiting";
  const name = sessionName(leader);
  const second = waiting
    ? `Leader 求助：${leader.escalation?.text ?? leader.brief?.ask ?? ""}`
    : leader.brief?.outcome && leader.attention !== "working"
      ? `结果：${leader.brief.outcome}`
      : status.doing || lastWords(hub, leader.id) || " ";
  const word = leader.ended ? "熄火" : ATTENTION_WORD[leader.attention];
  return (
    <Card accent={waiting ? "waiting" : "none"} selected={selected} onOpen={onOpen} label={`Leader ${name}，${word}，${second}`}>
      <div className="flex flex-col gap-1">
        <p className="flex min-w-0 items-center gap-2 text-base font-medium text-text">
          {leader.emoji ? (
            <span aria-hidden className="shrink-0">
              {leader.emoji}
            </span>
          ) : null}
          <span className="truncate @max-3xs:line-clamp-2 @max-3xs:whitespace-normal">{name}</span>
        </p>
        <p className="truncate text-sm text-secondary @max-3xs:line-clamp-2 @max-3xs:whitespace-normal">{second}</p>
        <div className="flex min-w-0 items-center gap-1 text-xs text-secondary">
          <span className="shrink-0">
            <StateLabel tone={leader.ended ? "offline" : ATTENTION_TONE[leader.attention]}>{word}</StateLabel>
          </span>
          <span aria-hidden className="shrink-0">
            ·
          </span>
          <LeaderStatusLine status={status} parts={["todos", "lines", "workers", "time"]} />
        </div>
      </div>
    </Card>
  );
}
