import { useState } from "react";

import { useHub } from "@/model/hub";
import { taskById } from "@/model/selectors";
import type { HubSnapshot, SessionView as Session } from "@/model/types";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";

import { nameOf } from "../layoutH/names";
import { ChangesPage, editsIn } from "./Enlarged";
import { tileWorkers, wallLeaders, wallState, WALL_STATE_WORD } from "./model";
import { StatusMark } from "./StatusMark";

/** Leaders that changed something, by project and start: what there is to review. */
export function reviewable(hub: HubSnapshot): Session[] {
  return wallLeaders(hub).filter(
    (l) => (l.linesAdded ?? 0) + (l.linesRemoved ?? 0) > 0 || Boolean(taskById(hub, l.taskId)?.edits.length) || [l, ...tileWorkers(hub, l)].some((s) => editsIn(hub, s.id).length > 0),
  );
}

/**
 * The 改动 tab (discussion 22, section 6): the Leaders that changed
 * files on the left, one 28 px row each with its lines; the chosen
 * one's files and diffs on the right, and 打开 to fill the wall with it.
 */
export function Review({ onOpen }: { onOpen: (id: string) => void }) {
  const hub = useHub();
  const list = reviewable(hub);
  const [picked, setPicked] = useState<string | undefined>();
  const chosen = list.find((l) => l.id === picked) ?? list[0];
  if (!chosen) return <EmptyState title="还没有改动" detail="Leader 改了文件以后，在这里看改了什么。" />;
  return (
    <div className="flex h-full min-h-0">
      <ul aria-label="有改动的 Leader" className="w-72 shrink-0 overflow-y-auto border-r border-border py-1">
        {list.map((l) => {
          const st = wallState(hub, l);
          const on = l.id === chosen.id;
          return (
            <li key={l.id}>
              <button
                type="button"
                aria-current={on ? "true" : undefined}
                aria-label={`${nameOf(l)}，${l.project}，${WALL_STATE_WORD[st]}，加了 ${l.linesAdded ?? 0} 行，删了 ${l.linesRemoved ?? 0} 行`}
                onClick={() => setPicked(l.id)}
                className={cn(
                  "flex h-7 w-full cursor-pointer items-center gap-1.5 px-3 text-left outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
                  on ? "bg-selected" : "hover:bg-hover",
                )}
              >
                <StatusMark state={st} />
                <span className="max-w-24 shrink-0 truncate text-xs text-secondary">{l.project}</span>
                <span className="min-w-0 flex-1 truncate text-row text-text">{nameOf(l)}</span>
                <span className="shrink-0 text-xs tabular-nums">
                  <span className="text-diff-added">+{l.linesAdded ?? 0}</span> <span className="text-diff-removed">−{l.linesRemoved ?? 0}</span>
                </span>
              </button>
            </li>
          );
        })}
      </ul>
      <section aria-label={`${nameOf(chosen)} 的改动`} className="flex min-w-0 flex-1 flex-col">
        <div className="flex h-10 shrink-0 items-center gap-2 border-b border-border px-3">
          <h2 className="min-w-0 flex-1 truncate text-row text-text">
            <span className="text-secondary">{chosen.project} · </span>
            {nameOf(chosen)}
          </h2>
          <Button size="sm" variant="ghost" onClick={() => onOpen(chosen.id)}>
            打开会话
          </Button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto max-w-3xl">
            <ChangesPage key={chosen.id} session={chosen} />
          </div>
        </div>
      </section>
    </div>
  );
}
