import { useSteadyList } from "@/app/useSteadyList";
import { keeperRow } from "@/model/cards";
import { useHub } from "@/model/hub";
import { leaderStatus } from "@/model/leaderStatus";
import { sessionName } from "@/model/selectors";
import type { SessionView } from "@/model/types";
import { ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { ProjectAvatar } from "@/ui/Avatar";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { ForwardIcon } from "@/ui/icons";
import { ListRow } from "@/ui/ListRow";
import { StateLabel } from "@/ui/StatusDot";

import { CardTimeText, StateText } from "../../cards/StateText";
import type { OpenSession } from "../parts";
import { projectLeaders } from "./data";

/** Leaders shown under a Keeper before 「还有 N 个 ›」 (19-agy M2: one or two lines). */
const SHOWN = 2;

/**
 * 仓库脉搏卡 (19-agy M2): one card per Keeper. Its head is 「acme-api
 * Keeper」 and its state; under it, indented, a line for each of its live
 * Leaders, two at most, then 「还有 N 个 ›」. One card with dividers, never
 * a card in a card (ui-guidelines 2.5). Lines keep their places (7.10).
 */
export function PulseCard({
  keeper,
  held,
  selectedId,
  onOpen,
  onMore,
}: {
  keeper: SessionView;
  held: boolean;
  selectedId?: string;
  onOpen: OpenSession;
  /** 「还有 N 个 ›」: the project's page. */
  onMore: () => void;
}) {
  const hub = useHub();
  const row = keeperRow(hub, keeper);
  const leaders = useSteadyList(projectLeaders(hub, keeper), (s) => s.id, held);
  const shown = leaders.slice(0, SHOWN);
  const more = leaders.length - shown.length;
  return (
    <Card padding="none" selected={selectedId === keeper.id}>
      <ListRow
        avatar={<ProjectAvatar project={keeper.project} />}
        title={row.name}
        qualifier={row.where}
        subtitle={<StateText state={row.state} />}
        chevron
        label={`${row.name}${row.where ? ` · ${row.where}` : ""}，${row.state.text}`}
        onOpen={() => onOpen(keeper.id)}
      />
      {shown.length ? (
        <ul aria-label={`${row.name} 的 Leader`} className="divide-y divide-border border-t border-border">
          {shown.map((l) => (
            <li key={l.id}>
              <PulseLine leader={l} selected={selectedId === l.id} onOpen={() => onOpen(l.id)} />
            </li>
          ))}
          {more > 0 ? (
            <li>
              <button
                type="button"
                onClick={onMore}
                className="flex min-h-11 w-full cursor-pointer items-center gap-3 px-4 py-2 text-left text-sm text-secondary transition-colors duration-fast outline-none hover:bg-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
              >
                <span aria-hidden className="w-9 shrink-0" />
                <span className="min-w-0 flex-1 truncate">还有 {more} 个 Leader</span>
                <ForwardIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
              </button>
            </li>
          ) : null}
        </ul>
      ) : null}
    </Card>
  );
}

/** One Leader under its Keeper: emoji and goal, then 「● 工作中 · 25 分钟」, the time never cut (7.8). */
function PulseLine({ leader, selected, onOpen }: { leader: SessionView; selected: boolean; onOpen: () => void }) {
  const hub = useHub();
  const status = leaderStatus(leader, hub.now);
  const name = sessionName(leader);
  const word = ATTENTION_WORD[leader.attention];
  return (
    <button
      type="button"
      aria-current={selected ? "true" : undefined}
      aria-label={`Leader ${name}，${word}${status.doing ? `，${status.doing}` : ""}`}
      onClick={onOpen}
      className={cn(
        "flex min-h-11 w-full cursor-pointer items-center gap-3 px-4 py-2 text-left transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
        selected ? "bg-selected" : "hover:bg-hover",
      )}
    >
      {/* Under the Keeper's avatar: the lines sit one step in. */}
      <span aria-hidden className="flex w-9 shrink-0 justify-center text-base">
        {leader.emoji ?? ""}
      </span>
      <span className="min-w-0 flex-1 truncate text-sm text-text">{name}</span>
      <span className="flex shrink-0 items-center gap-1 text-xs text-secondary">
        <StateLabel tone={ATTENTION_TONE[leader.attention]}>{word}</StateLabel>
        <span aria-hidden>·</span>
        <CardTimeText time={status.time} />
      </span>
    </button>
  );
}
