import type { CardState, CardTime } from "@/model/cards";
import { agoFor, duration } from "@/model/format";
import { Elapsed } from "@/ui/Elapsed";
import { StateLabel } from "@/ui/StatusDot";

/** A card's time: as given, or running by the minute (ui-guidelines 7.8). */
export function CardTimeText({ time }: { time: CardTime }) {
  if ("text" in time) return <span className="tabular-nums">{time.text}</span>;
  return <Elapsed since={time.since} now={time.now} every="minute" format={time.style === "for" ? duration : agoFor} />;
}

/**
 * A card's state line: dot and words, or words alone where the title says
 * the state; then what may be cut first; then the time, never cut (7.8).
 */
export function StateText({ state }: { state: CardState }) {
  return (
    <span className="flex min-w-0 items-center gap-1 text-xs text-secondary">
      <span className="shrink-0">{state.tone ? <StateLabel tone={state.tone}>{state.text}</StateLabel> : state.text}</span>
      {state.detail ? <span className={state.detailTone === "warning" ? "min-w-0 truncate text-working-text" : "min-w-0 truncate"}>· {state.detail}</span> : null}
      {state.time ? (
        <span className="shrink-0">
          · <CardTimeText time={state.time} />
        </span>
      ) : null}
    </span>
  );
}
