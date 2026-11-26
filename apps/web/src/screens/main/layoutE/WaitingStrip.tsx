import { useRef, useState } from "react";

import type { AnswerPick, WaitingCardData } from "@/model/cards";
import type { SessionView as Session } from "@/model/types";
import { cn } from "@/ui/cn";
import { SWIPE_IGNORE_ATTR } from "@/ui/swipe";

import { WaitingCard } from "../../cards/WaitingCard";
import type { OpenSession } from "../parts";

/**
 * 等你 on layout E's phone (19-agy M1): a strip of whole cards, one at a
 * time with the next one's edge showing, and 「2 / 3」 by the title. A
 * sideways swipe in it only changes cards, never brings the SuperAgent
 * in, not even at its ends (agy note 6): it is marked for the deck to
 * leave alone. Answered, a card says so on itself for 2 s, then leaves
 * and the next one slides into its place. Nothing to show: no strip at
 * all, not an empty one (19-pick, calm).
 */
export function WaitingStrip({
  waiting,
  dataFor,
  answerOn,
  onOpen,
}: {
  waiting: Session[];
  dataFor: (s: Session) => WaitingCardData;
  answerOn: (s: Session, data: WaitingCardData) => (pick: AnswerPick) => Promise<void>;
  onOpen: OpenSession;
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const [at, setAt] = useState(0);
  if (waiting.length === 0) return null;
  const many = waiting.length > 1;
  const shown = Math.min(at, waiting.length - 1) + 1;
  return (
    <section aria-label="等你" className="flex flex-col gap-2">
      <div className="flex min-h-8 items-center gap-2 px-4 pt-3">
        <h2 tabIndex={-1} className="min-w-0 flex-1 truncate text-xs text-secondary outline-none">
          等你
          <span className="ml-1.5 text-tertiary">{waiting.length}</span>
        </h2>
        {many ? (
          <span aria-hidden className="shrink-0 text-xs text-secondary tabular-nums">
            {shown} / {waiting.length}
          </span>
        ) : null}
      </div>
      <div
        ref={scroller}
        {...{ [SWIPE_IGNORE_ATTR]: "" }}
        onScroll={(e) => {
          const el = e.currentTarget;
          const first = el.firstElementChild;
          const step = first instanceof HTMLElement ? first.offsetWidth + 12 : el.clientWidth;
          setAt(Math.round(el.scrollLeft / Math.max(1, step)));
        }}
        className="flex snap-x snap-mandatory scroll-px-4 gap-3 overflow-x-auto overscroll-x-contain px-4 pb-1 *:*:h-full"
      >
        {waiting.map((s) => {
          const data = dataFor(s);
          return (
            <div key={s.id} data-waiting={s.id} className={cn("shrink-0 snap-start", many ? "w-11/12" : "w-full")}>
              <WaitingCard data={data} onOpen={() => onOpen(s.id)} onAnswer={answerOn(s, data)} />
            </div>
          );
        })}
      </div>
    </section>
  );
}
