import { useEffect, useState } from "react";

import { currentActivity } from "@/model/activity";
import { clock, duration, elapsed } from "@/model/format";
import { useNames } from "@/model/names";
import {
  mergeAdjacentTools,
  splitFinishedTurn,
  turnFileEdits,
  type TurnChanges,
  type TurnFileEdit,
} from "@/model/process";
import type { Resolution } from "@/model/transport";
import type { AttachmentView, Block, Role, TurnCause, TurnView } from "@/model/types";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { CodeBlock } from "@/ui/CodeBlock";
import { Disclosure } from "@/ui/Disclosure";
import { Elapsed } from "@/ui/Elapsed";
import {
  BackgroundTaskIcon,
  ChangesIcon,
  ContinuesIcon,
  CopyIcon,
  TeamIcon,
  WakeIcon,
  type Icon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LazyMarkdown } from "@/ui/LazyMarkdown";
import { Notice } from "@/ui/Notice";
import { Spinner } from "@/ui/Spinner";
import { Tooltip } from "@/ui/Tooltip";

import { InlineLeader } from "./LeaderEntry";
import { InteractionCard } from "./InteractionCard";
import { MediaBlock } from "./MediaBlock";
import { RawNotice } from "./RawNotice";
import { ProcessFold, StepChevron, SubagentStep, ThinkingStep, ToolsBlockView, WorkflowProgress } from "./ToolCalls";

const COPIED_MS = 1500;

/** Web variant of ui-guidelines 9.7 (spec E): shimmer text instead of Spinner on the running activity line. */
const USE_ACTIVITY_SHIMMER = true;

const CAUSE_ICON: Record<Exclude<TurnCause, "you">, Icon> = {
  background: BackgroundTaskIcon,
  wake: WakeIcon,
  continue: ContinuesIcon,
  team: TeamIcon,
};

function CauseMark({ cause }: { cause: TurnCause }) {
  if (cause === "you") return <span aria-hidden className="w-3.5 shrink-0 text-center text-tertiary">→</span>;
  const IconGlyph = CAUSE_ICON[cause];
  return <IconGlyph aria-hidden className="size-3.5 shrink-0 text-tertiary" />;
}

function timeRange(thing: ThingLike): string {
  if (thing.running) return `${clock(thing.startedAt)} 起`;
  return thing.endedAt ? `${clock(thing.startedAt)}–${clock(thing.endedAt)}` : clock(thing.startedAt);
}

type ThingLike = { startedAt: number; endedAt?: number; running: boolean };

import { groupThings, openByDefault, resultLines } from "@/model/things";

/**
 * The conversation as things that happened (docs/layout.md 11.3): the last
 * two open, the rest one block each with up to three result lines.
 *
 * While the agent works, one line at the end of the running turn says what
 * it does; when that thing is folded, the spinner sits on its title instead.
 */
export function Timeline({
  turns,
  role,
  live,
  now,
  onRespond,
  onOpenSession,
}: {
  turns: TurnView[];
  role: Role;
  /** The agent is working (not waiting on the user): the running turn shows what it does. */
  live: boolean;
  /** The Firelink's clock, for the times that run. */
  now: number;
  onRespond: (interactionId: string, resolution: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
}) {
  const names = useNames();
  const things = groupThings(turns, role, names.keeperWord);
  const [toggled, setToggled] = useState<Record<string, boolean>>({});
  const defaults = openByDefault(things);
  // A Keeper's Leaders show where it opened them; keep those things open.
  for (const thing of things) {
    if (thing.turns.some((t) => t.blocks.some((b) => b.kind === "leader"))) defaults.add(thing.id);
  }
  return (
    <ol className="flex flex-col gap-6">
      {things.map((thing) => {
        const open = toggled[thing.id] ?? defaults.has(thing.id);
        const { lines, more } = resultLines(thing);
        return (
          <li key={thing.id} className="motion-appear flex flex-col gap-1">
            <Disclosure
              look="row"
              open={open}
              onOpenChange={(next) => setToggled((t) => ({ ...t, [thing.id]: next }))}
              summary={
                <>
                  <span className="min-w-0 flex-1 truncate">{thing.title}</span>
                  {thing.running && live && !open ? <Spinner size="sm" label="工作中" /> : null}
                  <span className="shrink-0 text-xs text-tertiary tabular-nums">{timeRange(thing)}</span>
                </>
              }
            >
              <div className="flex flex-col gap-6 pt-3 pb-1">
                {thing.turns.map((turn, index) => (
                  <TurnBody key={turn.id} turn={turn} appear={index > 0} live={live} now={now} onRespond={onRespond} onOpenSession={onOpenSession} />
                ))}
              </div>
            </Disclosure>
            {!open ? (
              <ul className="ml-6 flex flex-col gap-0.5">
                {lines.map((line) => (
                  <li key={line.turnId} className="flex min-w-0 items-center gap-1.5 text-xs text-secondary">
                    <CauseMark cause={line.cause} />
                    <span className="truncate">{line.text}</span>
                    {line.unseen ? <span className="shrink-0 text-new-text">新</span> : null}
                  </li>
                ))}
                {more ? <li className="pl-6 text-xs text-tertiary">还有 {more} 条</li> : null}
              </ul>
            ) : null}
          </li>
        );
      })}
    </ol>
  );
}

function TurnBody({
  turn,
  appear = false,
  live,
  now,
  onRespond,
  onOpenSession,
}: {
  turn: TurnView;
  appear?: boolean;
  live: boolean;
  now: number;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
}) {
  const finished = turn.state === "done" || turn.state === "interrupted";
  const renderOutside = (block: Block) => <BlockView key={block.id} block={block} onRespond={onRespond} onOpenSession={onOpenSession} />;

  if (finished) {
    const pieces = splitFinishedTurn(turn.blocks);
    const foldCount = pieces.filter((p) => p.kind === "fold").length;
    const turnDuration =
      foldCount === 1 && turn.endedAt && turn.startedAt && turn.endedAt > turn.startedAt ? turn.endedAt - turn.startedAt : undefined;
    const changes = turnFileEdits(turn.blocks);

    return (
      <article className={cn("flex flex-col gap-4", appear && "motion-appear")}>
        <TurnStart turn={turn} />
        {pieces.map((piece) =>
          piece.kind === "fold" ? (
            <ProcessFold
              key={piece.id}
              blocks={piece.blocks}
              durationMs={turnDuration}
              autoOpen={piece.autoOpen}
              renderBlock={(b) => <BlockView block={b} onRespond={onRespond} onOpenSession={onOpenSession} />}
            />
          ) : (
            renderOutside(piece.block)
          ),
        )}
        {changes.files.length > 0 ? <TurnChangesCard changes={changes} /> : null}
        <TurnEnd turn={turn} live={live} now={now} />
        {turn.unseen ? <span className="self-start text-xs text-new-text">新</span> : null}
      </article>
    );
  }

  const blocks = mergeAdjacentTools(turn.blocks);
  return (
    <article className={cn("flex flex-col gap-4", appear && "motion-appear")}>
      <TurnStart turn={turn} />
      {blocks.map((block, index) => {
        if (block.kind === "tools") {
          return <ToolsBlockView key={block.id} calls={block.calls} activeBatchOpen={index === blocks.length - 1} />;
        }
        if (block.kind === "thinking") return <ThinkingStep key={block.id} block={block} />;
        if (block.kind === "subagent") return <SubagentStep key={block.id} block={block} />;
        return renderOutside(block);
      })}
      <TurnEnd turn={turn} live={live} now={now} />
      {turn.unseen ? <span className="self-start text-xs text-new-text">新</span> : null}
    </article>
  );
}

function ChangeFileRow({ file }: { file: TurnFileEdit }) {
  const [open, setOpen] = useState(false);
  const expandable = Boolean(file.diff);

  const rowClass =
    "flex min-h-ctl-xs w-full min-w-0 items-center gap-2 rounded-sm px-1.5 py-1 text-left transition-colors duration-fast hover:bg-hover";

  const pathSpan = (
    <span dir="rtl" className={cn("min-w-0 flex-1 truncate text-left font-mono text-xs text-text", !expandable && "select-text")}>
      <bdi dir="ltr">{file.path}</bdi>
    </span>
  );

  const content = (
    <>
      {!expandable ? <Tooltip label={file.path}>{pathSpan}</Tooltip> : pathSpan}
      {file.added || file.removed ? (
        <span className="shrink-0 font-mono text-xs tabular-nums">
          <span className="text-diff-added">+{file.added}</span>{" "}
          <span className="text-diff-removed">−{file.removed}</span>
        </span>
      ) : null}
      {expandable ? <StepChevron open={open} /> : null}
    </>
  );

  return (
    <li className="flex flex-col gap-1">
      {expandable ? (
        <Tooltip label={file.path}>
          <button
            type="button"
            aria-expanded={open}
            onClick={() => setOpen((v) => !v)}
            className={cn(
              rowClass,
              "cursor-pointer outline-none select-none active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            )}
          >
            {content}
          </button>
        </Tooltip>
      ) : (
        <div className={rowClass}>{content}</div>
      )}
      {open && file.diff ? <CodeBlock kind="diff" code={file.diff} label={`${file.path} 的改动`} /> : null}
    </li>
  );
}

/** Compact 「改动」 summary card shown after the final answer of a finished turn with file edits (spec E). */
function TurnChangesCard({ changes }: { changes: TurnChanges }) {
  const [showAll, setShowAll] = useState(false);
  const visible = showAll ? changes.files : changes.files.slice(0, 3);
  const rest = changes.files.length - visible.length;

  return (
    <Card padding="sm">
      <div className="flex flex-col gap-1.5">
        <div className="flex items-center gap-2">
          <ChangesIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
          <span className="min-w-0 flex-1 truncate text-sm font-medium text-text tabular-nums">
            改了 {changes.files.length} 个文件
          </span>
          {changes.added || changes.removed ? (
            <span className="shrink-0 font-mono text-xs tabular-nums">
              <span className="text-diff-added">+{changes.added}</span>{" "}
              <span className="text-diff-removed">−{changes.removed}</span>
            </span>
          ) : null}
        </div>
        <ul className="flex flex-col gap-0.5">
          {visible.map((file) => (
            <ChangeFileRow key={file.id} file={file} />
          ))}
        </ul>
        {rest > 0 ? (
          <button
            type="button"
            onClick={() => setShowAll(true)}
            className="flex min-h-ctl-xs w-full cursor-pointer items-center rounded-sm px-1.5 text-left text-xs text-secondary tabular-nums transition-colors duration-fast outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
          >
            还有 {rest} 个
          </button>
        ) : null}
      </div>
    </Card>
  );
}

/** Over a minute: the turn's own time, after the step's. */
const turnTotal = (ms: number) => (ms >= 60_000 ? `这一轮 ${duration(ms)}` : "");

/**
 * The turn's last line. Running: what it does now (「跑 `npm test` · 12 秒」),
 * using the `motion-shimmer` highlight sweep instead of a spinner (spec E / Web 9.7),
 * the step's time by the second and, past a minute, the turn's. Interrupted: when,
 * muted; the user stopped it, so it is not an error (5.5).
 */
function TurnEnd({ turn, live, now }: { turn: TurnView; live: boolean; now: number }) {
  if (turn.state === "interrupted") {
    return <p className="text-xs text-tertiary tabular-nums">已中断 · {clock(turn.endedAt ?? turn.startedAt)}</p>;
  }
  if (turn.state !== "running" || !live) return null;
  const activity = currentActivity(turn);
  return (
    <p className="flex h-6 min-w-0 items-center gap-2 text-sm text-secondary">
      {!USE_ACTIVITY_SHIMMER ? <Spinner size="sm" /> : null}
      <span className={cn("min-w-0 truncate", USE_ACTIVITY_SHIMMER && "motion-shimmer")}>
        {activity.verb}
        {activity.subject ? <span className="ml-1 font-mono text-xs">{activity.subject}</span> : null}
      </span>
      {activity.since !== undefined ? (
        <span className="shrink-0 text-xs text-tertiary tabular-nums">
          · <Elapsed since={activity.since} now={now} format={elapsed} />
        </span>
      ) : null}
      <span className="ml-auto shrink-0 text-xs text-tertiary tabular-nums">
        <Elapsed since={turn.startedAt} now={now} every="minute" format={turnTotal} />
      </span>
    </p>
  );
}

/** Right-aligned user bubble in Smith/Leader timelines with hover copy action under the bubble (200 ms leave delay). */
function UserMessageBubble({
  text,
  attachments,
  label,
  appear = false,
}: {
  text: string;
  attachments?: readonly AttachmentView[];
  label?: string;
  appear?: boolean;
}) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), COPIED_MS);
    return () => clearTimeout(timer);
  }, [copied]);

  const files = attachments ?? [];
  return (
    <div className={cn("group/msg flex max-w-3/4 flex-col items-end gap-1 self-end", appear && "motion-appear")}>
      {label ? <span className="text-xs text-tertiary">{label}</span> : null}
      {files.length > 0 ? <MediaBlock files={files} align="end" /> : null}
      {text ? (
        <>
          <div className="rounded-bubble bg-bubble-out px-4 py-2 text-md break-words whitespace-pre-wrap text-text select-text">
            {text}
          </div>
          <div className="flex items-center justify-end gap-0.5 opacity-0 transition-opacity duration-fast delay-200 group-hover/msg:opacity-100 group-hover/msg:delay-0 group-focus-within/msg:opacity-100 group-focus-within/msg:delay-0 pointer-coarse:opacity-100">
            <IconButton
              icon={CopyIcon}
              size="sm"
              shape="round"
              variant="ghost"
              label={copied ? "已复制" : "复制消息"}
              done={copied}
              onClick={() => {
                navigator.clipboard
                  ?.writeText(text)
                  .then(() => setCopied(true))
                  .catch(() => {});
              }}
            />
          </div>
        </>
      ) : null}
    </div>
  );
}

function TurnStart({ turn }: { turn: TurnView }) {
  if (turn.cause === "you") {
    return <UserMessageBubble text={turn.prompt} attachments={turn.attachments} />;
  }
  if (turn.cause === "team") {
    return <TeamWords texts={[turn.prompt]} />;
  }
  return (
    <p className="flex items-center gap-1.5 text-xs text-secondary">
      <CauseMark cause={turn.cause} />
      <span>{turn.prompt}</span>
    </p>
  );
}

/** 「队伍内部 · N 条」: the team's own words, faint and folded (11.3). */
function TeamWords({ texts }: { texts: string[] }) {
  return (
    <Disclosure
      summary={
        <>
          <TeamIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
          <span>队伍内部 · {texts.length} 条</span>
        </>
      }
    >
      <div className="mt-1.5 flex flex-col gap-1.5 rounded-lg bg-surface-sunken px-3 py-2">
        {texts.map((text) => (
          <p key={text} className="text-sm whitespace-pre-wrap text-secondary select-text">
            {text}
          </p>
        ))}
      </div>
    </Disclosure>
  );
}

function BlockView({
  block,
  onRespond,
  onOpenSession,
}: {
  block: Block;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
}) {
  switch (block.kind) {
    case "text":
      return (
        <div aria-busy={block.streaming || undefined}>
          <LazyMarkdown streaming={block.streaming}>{block.text}</LazyMarkdown>
        </div>
      );
    case "thinking":
      return <ThinkingStep block={block} />;
    case "tools":
      return <ToolsBlockView calls={block.calls} />;
    case "subagent":
      return <SubagentStep block={block} />;
    case "workflow":
      return <WorkflowProgress name={block.name} steps={block.steps} />;
    case "interaction":
      return <InteractionCard interaction={block.interaction} onRespond={(r) => onRespond(block.interaction.id, r)} />;
    case "notice":
      return <Notice tone={block.tone}>{block.text}</Notice>;
    case "rawNotice":
      return <RawNotice {...block} />;
    case "files":
      return <MediaBlock files={block.files} />;
    case "interjection":
      return <UserMessageBubble text={block.text} attachments={block.attachments} label="中途补充" appear />;
    case "team":
      return <TeamWords texts={block.texts} />;
    case "leader":
      return <InlineLeader sessionId={block.sessionId} onOpen={onOpenSession} />;
    // Drawn as a card in a chat (ChatTimeline); here, where it went, in one line.
    case "handoff":
      return (
        <p className="text-sm text-secondary">
          {block.sentAt ? "已交给" : "要交给"} {block.project}：{block.text}
        </p>
      );
  }
}
