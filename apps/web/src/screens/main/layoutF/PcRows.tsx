import type { ReactNode } from "react";

import { keeperRow } from "@/model/cards";
import { useHub } from "@/model/hub";
import { leaderStatus } from "@/model/leaderStatus";
import { sessionName } from "@/model/selectors";
import type { SessionView } from "@/model/types";
import { AGENT_NAME, ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { ProjectAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { StopIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import type { StateTone } from "@/ui/StatusDot";
import { StatusDot } from "@/ui/StatusDot";
import { Tooltip } from "@/ui/Tooltip";

import { LeaderStatusLine } from "../../cards/LeaderStatusLine";
import { StateText } from "../../cards/StateText";
import { readyForReview, waitingKind, type WaitingKind } from "./data";

const WORD_TONE: Record<StateTone, string> = {
  waiting: "text-waiting-text",
  working: "text-working-text",
  new: "text-new-text",
  idle: "text-idle-text",
  offline: "text-offline-text",
};

const ANSWER_WORD: Record<WaitingKind, string> = { permission: "允许…", question: "回答", plan: "看计划", dialog: "回答", ask: "回答" };

/**
 * A row's shell: the whole row selects (its open button, `data-f-open`,
 * is what J/K move the focus to); controls sit above it. Selected rows
 * take the selected background (aria-current).
 */
function RowShell({
  id,
  label,
  selected,
  onSelect,
  className,
  children,
}: {
  id: string;
  label: string;
  selected: boolean;
  onSelect: () => void;
  className: string;
  children: ReactNode;
}) {
  return (
    <div data-f-row={id} className={cn("group relative @container transition-colors duration-fast", selected ? "bg-selected" : "hover:bg-hover", className)}>
      <button
        type="button"
        data-f-open=""
        aria-label={label}
        aria-current={selected ? "true" : undefined}
        onClick={onSelect}
        className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      />
      {children}
    </div>
  );
}

/**
 * A Keeper heading its group: project, name, where it runs, its state;
 * one control on the right (1.4): 「派活」 opens a line under it (I), or,
 * while it asks, 「回答」 opens its question in place.
 */
export function PcKeeperHeader({
  keeper,
  selected,
  expanded,
  onSelect,
  onDispatch,
  onExpand,
}: {
  keeper: SessionView;
  selected: boolean;
  expanded: boolean;
  onSelect: () => void;
  onDispatch: () => void;
  onExpand: () => void;
}) {
  const hub = useHub();
  const row = keeperRow(hub, keeper);
  const waiting = keeper.attention === "waiting";
  return (
    <RowShell id={keeper.id} label={`${row.name}${row.where ? ` · ${row.where}` : ""}，${row.state.text}`} selected={selected} onSelect={onSelect} className="flex min-h-12 items-center gap-3 px-4 py-2">
      <span className="pointer-events-none">
        <ProjectAvatar project={keeper.project} size="sm" />
      </span>
      <span className="pointer-events-none flex min-w-0 flex-1 items-center gap-2">
        <span className="shrink-0 text-sm font-medium text-text">{row.name}</span>
        {row.where ? <span className="shrink-0 text-xs text-secondary">· {row.where}</span> : null}
        <span className="min-w-0 truncate">
          <StateText state={{ ...row.state, detail: [row.state.detail, keeper.machine].filter(Boolean).join(" · ") }} />
        </span>
      </span>
      <span className="relative z-10 shrink-0">
        {waiting ? (
          <Button size="sm" aria-expanded={expanded} onClick={onExpand}>
            回答
          </Button>
        ) : (
          <Tooltip label={`跟 ${row.name} 说（I）`}>
            <Button size="sm" onClick={onDispatch}>
              派活
            </Button>
          </Tooltip>
        )}
      </span>
    </RowShell>
  );
}

/**
 * A Leader in two lines (19-pick, agy note 2). Line 1: its state's dot,
 * emoji and goal, cut first; then, never cut (7.8), to-dos, lines,
 * Workers and their failures, time. Line 2: its state in words (4.3) and
 * what it is on, or what it asks; its agent and model, quieter, where
 * there is room; and its buttons by state: 插话 and 中断 while it works,
 * 回答 or 允许… while it waits (opening the question in place first),
 * 验收 once it is done.
 */
export function PcLeaderRow({
  leader,
  selected,
  expanded,
  interrupting,
  onSelect,
  onInterject,
  onInterrupt,
  onExpand,
  onReview,
}: {
  leader: SessionView;
  selected: boolean;
  expanded: boolean;
  interrupting: boolean;
  onSelect: () => void;
  onInterject: () => void;
  onInterrupt: () => void;
  onExpand: () => void;
  onReview: () => void;
}) {
  const hub = useHub();
  const status = leaderStatus(leader, hub.now);
  const name = sessionName(leader);
  const tone = leader.ended ? "offline" : ATTENTION_TONE[leader.attention];
  const word = leader.ended ? "熄火" : ATTENTION_WORD[leader.attention];
  const working = leader.attention === "working";
  const waiting = leader.attention === "waiting";
  const tail = waiting
    ? leader.escalation?.text ?? leader.brief?.ask ?? ""
    : working
      ? [status.doing, status.recent ? `最近：${status.recent}` : null].filter(Boolean).join(" · ")
      : leader.brief?.outcome
        ? `结果：${leader.brief.outcome}`
        : status.doing;
  return (
    <RowShell id={leader.id} label={`Leader ${name}，${word}${tail ? `，${tail}` : ""}`} selected={selected} onSelect={onSelect} className="flex flex-col gap-0.5 py-2 pr-3 pl-6">
      <span className="pointer-events-none flex min-w-0 items-center gap-2">
        <StatusDot tone={tone} />
        {leader.emoji ? (
          <span aria-hidden className="shrink-0 text-sm">
            {leader.emoji}
          </span>
        ) : null}
        <span className="min-w-0 flex-1 truncate text-sm text-text">{name}</span>
        <span className="shrink-0">
          <LeaderStatusLine status={status} parts={["todos", "lines", "workers", "time"]} />
        </span>
      </span>
      <span className="flex min-h-8 min-w-0 items-center gap-2 pl-4">
        <span className="pointer-events-none min-w-0 flex-1 truncate text-xs text-secondary">
          <span className={WORD_TONE[tone]}>{word}</span>
          {tail ? ` · ${tail}` : ""}
        </span>
        <span className="pointer-events-none hidden shrink-0 text-xs text-secondary @xl:inline">
          {AGENT_NAME[leader.agent]} · {leader.model}
        </span>
        <span className="relative z-10 flex shrink-0 items-center gap-1">
          {working ? (
            <>
              <Tooltip label="插话（I）">
                <Button size="sm" onClick={onInterject}>
                  插话
                </Button>
              </Tooltip>
              {leader.caps.interrupt ? <IconButton icon={StopIcon} label={`中断「${name}」这一轮`} hint="." size="sm" busy={interrupting} onClick={onInterrupt} /> : null}
            </>
          ) : waiting ? (
            <Button size="sm" aria-expanded={expanded} onClick={onExpand}>
              {ANSWER_WORD[waitingKind(hub, leader)]}
            </Button>
          ) : readyForReview(leader) ? (
            <Button size="sm" onClick={onReview}>
              验收
            </Button>
          ) : null}
        </span>
      </span>
    </RowShell>
  );
}
