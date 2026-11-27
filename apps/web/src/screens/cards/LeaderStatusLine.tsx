import type { ReactNode } from "react";

import { ALL_LEADER_STATUS_PARTS, leaderStatusSpoken, type LeaderStatus, type LeaderStatusPart } from "@/model/leaderStatus";
import { cn } from "@/ui/cn";
import { AlertIcon, TodoIcon } from "@/ui/icons";

import { CardTimeText } from "./StateText";

/**
 * What a Leader is doing now, in one line (docs/layout.md 12: the rows of
 * layouts H and I): 「正在跑 npm test · (to-do icon) 3/5 · +9 −1 · 25 分钟 · 2W · 1 错」.
 * Built by `leaderStatus()` from the session, so it only draws. The
 * words are cut first; the numbers and the time never are (ui-guidelines
 * 7.8). `parts` picks which show, in this order, for narrow rows or a
 * second line (`doing="recent"` shows the latest step instead). Only a
 * failed Worker takes a colour: the danger triangle and its count
 * (ui-guidelines 5.10); lines use the diff colours.
 */
export function LeaderStatusLine({
  status,
  parts = ALL_LEADER_STATUS_PARTS,
  doing = "now",
}: {
  status: LeaderStatus;
  parts?: readonly LeaderStatusPart[];
  /** The words: what it is on (`now`), or its latest step (`recent`, falling back to now). */
  doing?: "now" | "recent";
}) {
  const show = new Set(parts);
  const words = doing === "recent" ? (status.recent ?? status.doing) : status.doing;
  const items: Array<{ key: string; node: ReactNode; grow?: boolean }> = [];
  if (show.has("doing") && words) items.push({ key: "doing", node: <span className="min-w-0 truncate">{words}</span>, grow: true });
  if (show.has("todos") && status.todos) {
    items.push({
      key: "todos",
      node: (
        <span className="inline-flex items-center gap-0.5 tabular-nums">
          <TodoIcon aria-hidden className="size-3.5 shrink-0" />
          {status.todos.done}/{status.todos.total}
        </span>
      ),
    });
  }
  if (show.has("lines") && status.lines) {
    items.push({
      key: "lines",
      node: (
        <span className="tabular-nums">
          <span className="text-diff-added">+{status.lines.added}</span> <span className="text-diff-removed">−{status.lines.removed}</span>
        </span>
      ),
    });
  }
  if (show.has("time")) items.push({ key: "time", node: <CardTimeText time={status.time} /> });
  if (show.has("workers") && status.workers) {
    items.push({
      key: "workers",
      node: (
        <span className="inline-flex items-center gap-1 tabular-nums">
          {status.workers.total}W
          {status.workers.failed ? (
            <>
              <span aria-hidden>·</span>
              {/* An error is the danger triangle (ui-guidelines 5.10), never a red dot: the red dot means 要你回答. */}
              <span className="inline-flex items-center gap-0.5 text-danger">
                <AlertIcon aria-hidden className="size-3.5 shrink-0" />
                {status.workers.failed} 错
              </span>
            </>
          ) : null}
        </span>
      ),
    });
  }
  const spoken = leaderStatusSpoken({ ...status, doing: words }, show);
  return (
    <p className="flex min-w-0 items-center gap-1 text-xs text-secondary">
      {spoken ? <span className="sr-only">{spoken}</span> : null}
      {items.map((item, i) => (
        <span
          key={item.key}
          // The time is read with the rest from the screen; the others are said in `spoken`.
          aria-hidden={item.key === "time" ? undefined : true}
          className={cn("flex items-center gap-1", item.grow ? "min-w-0" : "shrink-0 whitespace-nowrap")}
        >
          {i > 0 ? <span aria-hidden>·</span> : null}
          {item.node}
        </span>
      ))}
    </p>
  );
}
