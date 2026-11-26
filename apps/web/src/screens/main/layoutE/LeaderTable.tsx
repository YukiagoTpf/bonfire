import { useEffect, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { leaderStatus, leaderStatusSpoken, ALL_LEADER_STATUS_PARTS } from "@/model/leaderStatus";
import { sessionName } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { ProjectAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { ForwardIcon, InterjectIcon, StopIcon, TodoIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { Tabs } from "@/ui/Tabs";

import { StateText } from "../../cards/StateText";
import type { OpenSession } from "../parts";
import { INTERJECTED_WORDS, InterjectInput, type Interjected } from "./InterjectInput";
import { ANSWERED_MS } from "./useWaiting";

type Filter = "all" | "trouble";

/** Waiting on the user, or a Worker failed: what 「等你和出错」 keeps. */
const inTrouble = (s: Session) => s.attention === "waiting" || (s.workers?.failed ?? 0) > 0;

/**
 * The desktop's Leader monitor (19-agy P1): every running Leader in one
 * row, 0 steps to see what all of them do: project, goal, what it is on,
 * to-dos, state and time, Workers (and how many failed), lines changed.
 * The row opens the Leader; in it, 插话 opens a line right under the row
 * and 中断 stops this turn (both on the row, so neither needs the page).
 * Narrow (a pinned SuperAgent beside it): the to-dos, then the lines,
 * give way; the words are cut before any number or time (7.8).
 */
export function LeaderTable({ leaders, selectedId, onOpen }: { leaders: Session[]; selectedId?: string; onOpen: OpenSession }) {
  const [filter, setFilter] = useState<Filter>("all");
  const [talking, setTalking] = useState<string | undefined>();
  const trouble = leaders.filter(inTrouble).length;
  const rows = filter === "all" ? leaders : leaders.filter(inTrouble);
  if (leaders.length === 0) return null;
  return (
    <section aria-label="在跑的 Leader" className="flex flex-col gap-2">
      <SectionHeader
        inset
        title="在跑的 Leader"
        count={leaders.length}
        trailing={
          trouble ? (
            <Tabs
              label="列出哪些 Leader"
              value={filter}
              onChange={setFilter}
              items={[
                { value: "all", label: "全部", count: leaders.length },
                { value: "trouble", label: "等你和出错", count: trouble },
              ]}
            />
          ) : undefined
        }
      />
      <div className="@container overflow-hidden rounded-xl border border-border bg-surface">
        <div aria-hidden className="flex items-center gap-3 border-b border-border px-4 py-2 text-xs text-secondary">
          <span className="w-32 shrink-0">项目</span>
          <span className="min-w-0 flex-1">目标</span>
          <span className="min-w-0 flex-1">在做</span>
          <span className="w-14 shrink-0 @max-4xl:hidden">待办</span>
          <span className="w-32 shrink-0">状态</span>
          <span className="w-16 shrink-0">队伍</span>
          <span className="w-24 shrink-0 @max-3xl:hidden">改动</span>
          <span className="w-24 shrink-0" />
        </div>
        <ul className="divide-y divide-border">
          {rows.map((l) => (
            <LeaderTableRow
              key={l.id}
              leader={l}
              selected={l.id === selectedId}
              talking={talking === l.id}
              onTalk={(on) => setTalking(on ? l.id : undefined)}
              onOpen={onOpen}
            />
          ))}
        </ul>
      </div>
    </section>
  );
}

function LeaderTableRow({
  leader,
  selected,
  talking,
  onTalk,
  onOpen,
}: {
  leader: Session;
  selected: boolean;
  talking: boolean;
  onTalk: (on: boolean) => void;
  onOpen: OpenSession;
}) {
  const hub = useHub();
  const transport = useTransport();
  const [stopping, setStopping] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [said, setSaid] = useState<Interjected | null>(null);
  useEffect(() => {
    if (!said) return;
    const timer = setTimeout(() => setSaid(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [said]);
  const status = leaderStatus(leader, hub.now);
  const name = sessionName(leader);
  const working = leader.attention === "working";
  const word = ATTENTION_WORD[leader.attention];
  const spoken = leaderStatusSpoken(status, new Set(ALL_LEADER_STATUS_PARTS));
  const time = status.time;
  return (
    <li>
      <div className={cn("relative flex min-h-12 items-center gap-3 px-4 py-2 transition-colors duration-fast", selected ? "bg-selected" : "hover:bg-hover")}>
        <button
          type="button"
          aria-label={`${name}，${leader.project}，${word}${spoken ? `，${spoken}` : ""}`}
          aria-current={selected ? "true" : undefined}
          onClick={() => onOpen(leader.id)}
          className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
        />
        <span aria-hidden className="pointer-events-none flex w-32 shrink-0 items-center gap-2">
          <ProjectAvatar project={leader.project} size="xs" />
          <span className="min-w-0 truncate text-xs text-secondary">{leader.project}</span>
        </span>
        <span aria-hidden className="pointer-events-none flex min-w-0 flex-1 items-center gap-1.5">
          {leader.emoji ? <span className="shrink-0 text-sm">{leader.emoji}</span> : null}
          <span className="min-w-0 truncate text-sm text-text">{name}</span>
        </span>
        <span aria-hidden className="pointer-events-none min-w-0 flex-1 truncate text-xs text-secondary">
          {status.doing}
        </span>
        <span aria-hidden className="pointer-events-none flex w-14 shrink-0 items-center gap-0.5 text-xs text-secondary tabular-nums @max-4xl:hidden">
          {status.todos ? (
            <>
              <TodoIcon className="size-3.5 shrink-0" />
              {status.todos.done}/{status.todos.total}
            </>
          ) : null}
        </span>
        <span className="pointer-events-none flex w-32 shrink-0">
          <StateText state={{ tone: ATTENTION_TONE[leader.attention], text: word, time }} />
        </span>
        <span aria-hidden className="pointer-events-none w-16 shrink-0 text-xs text-secondary tabular-nums">
          {status.workers ? (
            <>
              {status.workers.total}W{status.workers.failed ? <span className="text-danger"> · {status.workers.failed} 错</span> : null}
            </>
          ) : null}
        </span>
        <span aria-hidden className="pointer-events-none w-24 shrink-0 text-xs tabular-nums @max-3xl:hidden">
          {status.lines ? (
            <>
              <span className="text-diff-added">+{status.lines.added}</span> <span className="text-diff-removed">−{status.lines.removed}</span>
            </>
          ) : null}
        </span>
        <span className="relative z-10 flex w-24 shrink-0 items-center justify-end gap-0.5">
          <IconButton icon={InterjectIcon} label={`插话给「${name}」`} aria-expanded={talking} variant={talking ? "secondary" : "ghost"} onClick={() => onTalk(!talking)} />
          {leader.caps.interrupt ? (
            <IconButton
              icon={StopIcon}
              label={`中断「${name}」这一轮`}
              disabled={!working}
              busy={stopping}
              onClick={() => {
                setStopping(true);
                setError(null);
                transport
                  .interrupt(leader.id)
                  .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
                  .finally(() => setStopping(false));
              }}
            />
          ) : (
            <span className="size-9" />
          )}
          <ForwardIcon aria-hidden className="pointer-events-none size-4 shrink-0 text-tertiary" />
        </span>
      </div>
      {talking || said || error ? (
        <div className="flex gap-3 px-4 pb-3">
          <span aria-hidden className="w-32 shrink-0" />
          <div className="flex min-w-0 flex-1 flex-col gap-2">
            {talking ? (
              <InterjectInput
                session={leader}
                onCancel={() => onTalk(false)}
                onSent={(how) => {
                  onTalk(false);
                  setSaid(how);
                }}
              />
            ) : null}
            {said ? <Notice tone="done">{`${INTERJECTED_WORDS[said]}：${name}`}</Notice> : null}
            {error ? (
              <Notice tone="error" onDismiss={() => setError(null)}>
                {error}
              </Notice>
            ) : null}
          </div>
        </div>
      ) : null}
    </li>
  );
}
