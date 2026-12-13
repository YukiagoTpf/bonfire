import type { ReactNode } from "react";

import { currentActivity } from "@/model/activity";
import { clock } from "@/model/format";
import {
  mergeAdjacentTools,
  relativeToCwd,
  splitFinishedTurn,
  turnFileEdits,
} from "@/model/process";
import type { OutgoingMessage } from "@/model/outgoingMessages";
import type { Resolution } from "@/model/transport";
import type { AgentKind, AttachmentView, Block, SessionView, TurnCause, TurnView } from "@/model/types";
import { Changes, ThinkingLine, turnChangesToProps } from "@/ui/agent";
import { AgentMark } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { Disclosure } from "@/ui/Disclosure";
import {
  BackgroundTaskIcon,
  ContinuesIcon,
  InterjectIcon,
  ProjectKeeperIcon,
  TeamIcon,
  WakeIcon,
  type Icon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LazyMarkdown } from "@/ui/LazyMarkdown";
import { Notice } from "@/ui/Notice";
import { copyIconProps, useCopy } from "@/ui/useCopy";

import { InlineLeader } from "./LeaderEntry";
import { InteractionCard } from "./InteractionCard";
import { MediaBlock } from "./MediaBlock";
import { OutgoingBubble } from "./OutgoingBubble";
import { PortChips } from "./PortChips";
import { RawNotice } from "./RawNotice";
import {
  ProcessFold,
  SessionCwdProvider,
  SubagentStep,
  ThinkingStep,
  ToolsBlockView,
  useSessionCwd,
  WorkflowProgress,
} from "./ToolCalls";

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

/** Who sent the opening instruction to a Keeper-started Leader or Leader-started Worker (layout 13.5, 13.6). */
export type TimelineOrigin =
  | { kind: "keeper"; label: string }
  | { kind: "leader"; label: string; agent: AgentKind };

function hasSubstantiveTurnContent(turn: TurnView): boolean {
  if (turn.launchedWorkers && turn.launchedWorkers.length > 0) return true;
  return turn.blocks.some((b) => {
    if (b.kind === "team") return false;
    if (b.kind === "text") return b.text.trim() !== "";
    return true;
  });
}

/**
 * The conversation, every turn in full (docs/layout.md 11.3, 13.5): your words
 * and the agent's replies always show. The only fold is inside a finished turn,
 * where the steps before the final reply become one 「已处理 …」 line.
 *
 * While the agent works, one line at the end of the running turn says what
 * it does.
 */
export function Timeline({
  turns,
  outgoing,
  session,
  cwd,
  live,
  now,
  origin,
  renderOriginPrompt,
  hideInternalWakes = false,
  renderLaunchedWorkers,
  waitingForWorkers,
  onRespond,
  onOpenSession,
  onRetryOutgoing,
  onOpenTerminal,
}: {
  turns: TurnView[];
  /** Optimistic local user bubbles for in-flight or unconfirmed sends. */
  outgoing?: readonly OutgoingMessage[];
  /** Present on session screens so finished replies can offer localhost port shortcuts. */
  session?: SessionView;
  /** The session's working directory (`SessionView.cwd`), used to shorten paths inside it. */
  cwd?: string;
  /** The agent is working (not waiting on the user): the running turn shows what it does. */
  live: boolean;
  /** The Firelink's clock, for the times that run. */
  now: number;
  /** Sender shown above the first turn's incoming left bubble (Keeper -> Leader, or Leader -> Worker). */
  origin?: TimelineOrigin;
  /** Optional custom renderer for the first Leader/Keeper prompt bubble (docs/layout.md 13.5, 14.2). */
  renderOriginPrompt?: (turn: TurnView, index: number) => ReactNode;
  /** Hide pure internal Leader/Worker wake dividers and chatter (layout 13.1, 13.5). */
  hideInternalWakes?: boolean;
  /** Render inline Worker cards right after a turn that launched Workers (layout 13.5, 14.2). */
  renderLaunchedWorkers?: (workerIds: readonly string[], turn: TurnView) => ReactNode;
  /** End-of-timeline 「在等 Worker」 indicator when the Leader finished while Workers still run. */
  waitingForWorkers?: ReactNode;
  onRespond: (interactionId: string, resolution: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onRetryOutgoing?: (localId: string) => void;
  onOpenTerminal?: () => void;
}) {
  const visibleTurns = hideInternalWakes
    ? turns.filter((turn, index) => {
        if (index === 0 && (origin || renderOriginPrompt) && turn.prompt.trim()) return true;
        if (turn.cause === "wake" || turn.cause === "team") {
          return hasSubstantiveTurnContent(turn);
        }
        return true;
      })
    : turns;
  // One live line per timeline: only the newest running turn says what the agent does (design-system 6).
  const liveTurnId = live ? visibleTurns.findLast((t) => t.state === "running")?.id : undefined;
  return (
    <SessionCwdProvider cwd={cwd}>
      <ol className="flex flex-col gap-6">
        {visibleTurns.map((turn, index) => {
          const originNode = renderOriginPrompt?.(turn, index) ?? null;
          const launchedWorkersNode =
            renderLaunchedWorkers && turn.launchedWorkers && turn.launchedWorkers.length > 0
              ? renderLaunchedWorkers(turn.launchedWorkers, turn)
              : null;
          return (
            <li key={turn.id} className="flex flex-col">
              <TurnBody
                turn={turn}
                session={session}
                appear
                live={turn.id === liveTurnId}
                now={now}
                origin={index === 0 ? origin : undefined}
                originNode={originNode}
                hideInternalWakes={hideInternalWakes}
                launchedWorkersNode={launchedWorkersNode}
                onRespond={onRespond}
                onOpenSession={onOpenSession}
                onOpenTerminal={onOpenTerminal}
              />
            </li>
          );
        })}
        {outgoing?.map((item) => (
          <li key={item.localId} className="flex flex-col">
            <OutgoingBubble message={item} onRetry={onRetryOutgoing} onOpenTerminal={onOpenTerminal} />
          </li>
        ))}
        {!live && waitingForWorkers ? <li className="flex flex-col">{waitingForWorkers}</li> : null}
      </ol>
    </SessionCwdProvider>
  );
}

function TurnBody({
  turn,
  session,
  appear = false,
  live,
  now,
  origin,
  originNode,
  hideInternalWakes = false,
  launchedWorkersNode,
  onRespond,
  onOpenSession,
  onOpenTerminal,
}: {
  turn: TurnView;
  session?: SessionView;
  appear?: boolean;
  live: boolean;
  now: number;
  origin?: TimelineOrigin;
  originNode?: ReactNode;
  hideInternalWakes?: boolean;
  launchedWorkersNode?: ReactNode;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenTerminal?: () => void;
}) {
  const finished = turn.state === "done" || turn.state === "interrupted";
  const filteredBlocks = hideInternalWakes ? turn.blocks.filter((b) => b.kind !== "team") : turn.blocks;
  const lastText = filteredBlocks.findLast((b) => b.kind === "text" && b.text.trim() !== "");
  const renderOutside = (block: Block) => {
    const node = <BlockView key={block.id} block={block} onRespond={onRespond} onOpenSession={onOpenSession} onOpenTerminal={onOpenTerminal} />;
    if (block.kind === "text" && block === lastText && session) {
      return (
        <div key={block.id} className="flex flex-col gap-2">
          <BlockView block={block} onRespond={onRespond} onOpenSession={onOpenSession} onOpenTerminal={onOpenTerminal} />
          <PortChips session={session} text={block.text} streaming={block.streaming} />
        </div>
      );
    }
    return node;
  };

  const cwd = useSessionCwd();
  if (finished) {
    const pieces = splitFinishedTurn(filteredBlocks);
    const foldCount = pieces.filter((p) => p.kind === "fold").length;
    const turnDuration =
      foldCount === 1 && turn.endedAt !== undefined && turn.endedAt > turn.startedAt ? turn.endedAt - turn.startedAt : undefined;
    const changes = turnFileEdits(filteredBlocks);

    return (
      <article className={cn("flex flex-col gap-4", appear && "motion-appear")}>
        {originNode ?? <TurnStart turn={turn} origin={origin} hideInternalWakes={hideInternalWakes} />}
        {pieces.map((piece) =>
          piece.kind === "fold" ? (
            <ProcessFold
              key={piece.id}
              blocks={piece.blocks}
              durationMs={turnDuration}
              autoOpen={piece.autoOpen}
              showFiles={changes.files.length === 0}
              renderBlock={(b) => <BlockView block={b} onRespond={onRespond} onOpenSession={onOpenSession} onOpenTerminal={onOpenTerminal} />}
            />
          ) : (
            renderOutside(piece.block)
          ),
        )}
        {changes.files.length > 0 ? <Changes {...turnChangesToProps(changes, cwd, { maxVisible: 3 })} /> : null}
        {launchedWorkersNode}
        <TurnEnd turn={turn} session={session} live={live} now={now} />
        {turn.unseen ? <span className="self-start text-xs text-new-text">新</span> : null}
      </article>
    );
  }

  const blocks = mergeAdjacentTools(filteredBlocks);
  return (
    <article className={cn("flex flex-col gap-4", appear && "motion-appear")}>
      {originNode ?? <TurnStart turn={turn} origin={origin} hideInternalWakes={hideInternalWakes} />}
      {blocks.map((block, index) => {
        if (block.kind === "tools") {
          return <ToolsBlockView key={block.id} calls={block.calls} activeBatchOpen={index === blocks.length - 1} />;
        }
        if (block.kind === "thinking") return <ThinkingStep key={block.id} block={block} />;
        if (block.kind === "subagent") return <SubagentStep key={block.id} block={block} />;
        return renderOutside(block);
      })}
      {launchedWorkersNode}
      <TurnEnd turn={turn} session={session} live={live} now={now} />
      {turn.unseen ? <span className="self-start text-xs text-new-text">新</span> : null}
    </article>
  );
}

/**
 * The turn's last line. Running: delegates to `ThinkingLine` (`OrbitSpinner` +
 * rolling stage text + elapsed step/turn time, design-system 6). Interrupted:
 * when, muted; the user stopped it, so it is not an error (5.5).
 */
function TurnEnd({ turn, session, live, now }: { turn: TurnView; session?: SessionView; live: boolean; now: number }) {
  const cwd = useSessionCwd();
  if (turn.state === "interrupted") {
    return <p className="text-xs text-tertiary tabular-nums">已中断 · {clock(turn.endedAt ?? turn.startedAt)}</p>;
  }
  if (turn.state !== "running" || !live) return null;
  const activity = turn.blocks.length === 0 && session?.activity ? { verb: session.activity } : currentActivity(turn);
  const subject = activity.subject ? relativeToCwd(activity.subject, cwd) : undefined;
  return (
    <ThinkingLine
      state="live"
      stage={activity.verb}
      subject={subject}
      since={activity.since}
      turnStartedAt={turn.startedAt}
      now={now}
    />
  );
}

/** Right-aligned user bubble in Keeper/Leader timelines with hover copy action under the bubble (200 ms leave delay). */
function UserMessageBubble({
  text,
  attachments,
  label,
  interjection = false,
  appear = false,
}: {
  text: string;
  attachments?: readonly AttachmentView[];
  label?: string;
  interjection?: boolean;
  appear?: boolean;
}) {
  const { state, copy } = useCopy();

  const files = attachments ?? [];
  return (
    <div className={cn("group/msg flex max-w-3/4 flex-col items-end gap-1 self-end", appear && "motion-appear")}>
      {label ? (
        <span className="inline-flex items-center gap-1 text-xs text-tertiary">
          {interjection ? <InterjectIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" /> : null}
          <span>{label}</span>
        </span>
      ) : null}
      {files.length > 0 ? <MediaBlock files={files} align="end" /> : null}
      {text ? (
        <>
          <div className="rounded-bubble bg-bubble-out px-4 py-2 text-md break-words whitespace-pre-wrap text-text select-text">
            {text}
          </div>
          <div className={cn(
            "flex items-center justify-end gap-0.5 opacity-0 transition-opacity duration-fast delay-200 group-hover/msg:opacity-100 group-hover/msg:delay-0 group-focus-within/msg:opacity-100 group-focus-within/msg:delay-0 pointer-coarse:opacity-100",
            state !== "idle" && "opacity-100 delay-0",
          )}>
            <IconButton
              {...copyIconProps(state, "复制消息")}
              size="sm"
              shape="round"
              variant="ghost"
              onClick={() => void copy(text)}
            />
          </div>
        </>
      ) : null}
    </div>
  );
}

/** Left-aligned opening instruction bubble sent by a project Keeper or owning Leader (layout 13.5, 13.6). */
function OriginMessageBubble({ origin, text }: { origin: TimelineOrigin; text: string }) {
  return (
    <div data-origin-bubble={origin.kind} className="flex max-w-3/4 flex-col items-start gap-1 self-start">
      <div className="flex items-center gap-1.5 text-xs text-secondary">
        {origin.kind === "keeper" ? (
          <ProjectKeeperIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
        ) : (
          <AgentMark agent={origin.agent} />
        )}
        <span className="truncate font-medium">{origin.label}</span>
      </div>
      <div className="rounded-bubble border-hairline border-border bg-surface px-4 py-2 text-md break-words whitespace-pre-wrap text-text select-text">
        {text}
      </div>
    </div>
  );
}

function TurnStart({
  turn,
  origin,
  hideInternalWakes = false,
}: {
  turn: TurnView;
  origin?: TimelineOrigin;
  hideInternalWakes?: boolean;
}) {
  if (origin && turn.prompt.trim()) {
    return <OriginMessageBubble origin={origin} text={turn.prompt} />;
  }
  if (turn.cause === "you") {
    return <UserMessageBubble text={turn.prompt} attachments={turn.attachments} />;
  }
  if (hideInternalWakes && (turn.cause === "team" || turn.cause === "wake")) {
    return null;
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
  onOpenTerminal,
}: {
  block: Block;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenTerminal?: () => void;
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
      return <InteractionCard interaction={block.interaction} onOpenTerminal={onOpenTerminal} onRespond={(r) => onRespond(block.interaction.id, r)} />;
    case "notice":
      return <Notice tone={block.tone}>{block.text}</Notice>;
    case "rawNotice":
      return <RawNotice {...block} />;
    case "files":
      return <MediaBlock files={block.files} />;
    case "interjection":
      return <UserMessageBubble text={block.text} attachments={block.attachments} label="中途补充" interjection appear />;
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
