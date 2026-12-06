import { useState } from "react";

import { useHub } from "@/model/hub";
import { hasParentToldTrouble } from "@/model/trouble";
import type { SessionView as Session } from "@/model/types";
import { cn } from "@/ui/cn";
import { ForwardIcon } from "@/ui/icons";
import { Reveal } from "@/ui/Reveal";

import { nameOf } from "../main/layoutH/names";
import { mostPressing, sessionState } from "../main/layoutI/model";
import { STATE_WORDS, StateMark } from "../main/layoutI/StateMark";
import { ParentToldNote } from "./TroubleNotice";

/**
 * Single-line disclosure of a Leader's Workers at the top of its conversation
 * (IA-1 UPDATE, ia-common rule 5): 「Worker N 个在跑：<what>  展开 ›」,
 * unfolding to rows of state mark + name; clicking a Worker opens it read-only beside.
 */
export function WorkerDisclosure({
  workers,
  openWorkerId,
  open: controlledOpen,
  onOpenChange,
  onOpenWorker,
}: {
  workers: Session[];
  openWorkerId?: string;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  onOpenWorker: (id: string) => void;
}) {
  const hub = useHub();
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false);
  if (workers.length === 0) return null;

  const isOpen = controlledOpen ?? uncontrolledOpen;
  const setOpen = (next: boolean) => {
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };

  const states = workers.map((w) => sessionState(hub, w));
  const summaryState = mostPressing(states);
  const running = workers.filter((_, i) => states[i] === "working");
  const asking = workers.filter((_, i) => states[i] === "asks");
  const lead = asking[0] ?? running[0] ?? workers.find((w) => !w.ended) ?? workers[0];
  const what = lead?.brief?.now || (lead ? nameOf(lead) : "");

  const parts = [`${workers.length} 个 Worker`];
  if (asking.length > 0) parts.push(`${asking.length} 个要你回答`);
  if (running.length > 0) parts.push(`${running.length} 个在跑`);
  const summary = what ? `${parts.join(" · ")}：${what}` : parts.join(" · ");

  return (
    <div className="rounded-lg border border-border bg-surface">
      <button
        type="button"
        data-worker-disclosure=""
        aria-expanded={isOpen}
        aria-label={`${summary}（${workers.length} 个 Worker）`}
        onClick={() => setOpen(!isOpen)}
        className="flex min-h-ctl-md w-full min-w-0 cursor-pointer items-center gap-2 rounded-lg px-3 py-1.5 text-left text-xs text-secondary outline-none select-none hover:bg-hover hover:text-text active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      >
        <StateMark state={summaryState} />
        <span className="min-w-0 flex-1 truncate">{summary}</span>
        <span className="shrink-0 text-tertiary">{isOpen ? "收起" : "展开"}</span>
        <span aria-hidden className={cn("inline-flex shrink-0 transition-transform duration-fast ease-standard", isOpen && "rotate-90")}>
          <ForwardIcon aria-hidden className="size-3.5 text-tertiary" />
        </span>
      </button>
      <Reveal open={isOpen}>
        {isOpen ? (
          <ul aria-label="Worker" className="flex flex-col gap-0.5 border-t border-border p-1">
            {workers.map((w) => {
              const state = sessionState(hub, w);
              return (
                <li key={w.id}>
                  <button
                    type="button"
                    data-worker={w.id}
                    aria-pressed={openWorkerId === w.id}
                    aria-label={`Worker ${nameOf(w)}，${STATE_WORDS[state]}`}
                    onClick={() => onOpenWorker(w.id)}
                    className={cn(
                      "flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs text-text outline-none select-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
                      openWorkerId === w.id ? "bg-selected" : "hover:bg-hover active:bg-selected",
                    )}
                  >
                    <StateMark state={state} />
                    <span className={cn("min-w-0 flex-1 truncate", state === "unseen" && "font-medium")}>{nameOf(w)}</span>
                    {hasParentToldTrouble(hub, w) ? (
                      <span className="max-w-44 shrink-0 truncate">
                        <ParentToldNote session={w} />
                      </span>
                    ) : null}
                  </button>
                </li>
              );
            })}
          </ul>
        ) : null}
      </Reveal>
    </div>
  );
}
