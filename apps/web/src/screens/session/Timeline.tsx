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
import type { AttachmentView, Block, SessionView, TurnCause, TurnView } from "@/model/types";
import { Changes, ThinkingLine, turnChangesToProps } from "@/ui/agent";
import { cn } from "@/ui/cn";
import { Disclosure } from "@/ui/Disclosure";
import {
  BackgroundTaskIcon,
  ContinuesIcon,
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

/**
 * The conversation, every turn in full (docs/layout.md 11.3): your words and
 * the agent's replies always show. The only fold is inside a finished turn,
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
  onRespond,
  onOpenSession,
  onRetryOutgoing,
  onOpenTerminal,
  renderOriginPrompt,
  renderLaunchedWorkers,
  hideInternalWakes = false,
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
  onRespond: (interactionId: string, resolution: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onRetryOutgoing?: (localId: string) => void;
  onOpenTerminal?: () => void;
  /** Optional renderer for the first Leader/Keeper prompt bubble (docs/layout.md 13.5, 14.2). */
  renderOriginPrompt?: (turn: TurnView, index: number) => React.ReactNode;
  /** Optional renderer for inline Worker cards launched during a turn (docs/layout.md 13.5, 14.2). */
  renderLaunchedWorkers?: (workerIds: readonly string[], turn: TurnView) => React.ReactNode;
  /** Suppress pure internal wake prompts with no visible output (docs/layout.md 13.1, 13.5). */
  hideInternalWakes?: boolean;
}) {
  // One live line per timeline: only the newest running turn says what the agent does (design-system 6).
  const liveTurnId = live ? turns.findLast((t) => t.state === "running")?.id : undefined;
  return (
    <SessionCwdProvider cwd={cwd}>
      <ol className="flex flex-col gap-6">
        {turns.map((turn, index) => {
          if (
            hideInternalWakes &&
            turn.cause === "wake" &&
            turn.blocks.length === 0 &&
            !(turn.launchedWorkers && turn.launchedWorkers.length > 0)
          ) {
            return null;
          }
          const originNode = renderOriginPrompt?.(turn, index) ?? null;
          const workersNode =
            turn.launchedWorkers && turn.launchedWorkers.length > 0
              ? (renderLaunchedWorkers?.(turn.launchedWorkers, turn) ?? null)
              : null;
          return (
            <li key={turn.id} className="flex flex-col">
              <TurnBody
                turn={turn}
                session={session}
                appear
                live={turn.id === liveTurnId}
                now={now}
                originNode={originNode}
                workersNode={workersNode}
                hideWakePrompt={hideInternalWakes && turn.cause === "wake"}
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
  originNode,
  workersNode,
  hideWakePrompt = false,
  onRespond,
  onOpenSession,
  onOpenTerminal,
}: {
  turn: TurnView;
  session?: SessionView;
  appear?: boolean;
  live: boolean;
  now: number;
  originNode?: React.ReactNode;
  workersNode?: React.ReactNode;
  hideWakePrompt?: boolean;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenTerminal?: () => void;
}) {
  const finished = turn.state === "done" || turn.state === "interrupted";
  const lastText = turn.blocks.findLast((b) => b.kind === "text" && b.text.trim() !== "");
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
    const pieces = splitFinishedTurn(turn.blocks);
    const foldCount = pieces.filter((p) => p.kind === "fold").length;
    const turnDuration =
      foldCount === 1 && turn.endedAt !== undefined && turn.endedAt > turn.startedAt ? turn.endedAt - turn.startedAt : undefined;
    const changes = turnFileEdits(turn.blocks);

    return (
      <article className={cn("flex flex-col gap-4", appear && "motion-appear")}>
        {originNode ?? (hideWakePrompt ? null : <TurnStart turn={turn} />)}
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
        {workersNode}
        <TurnEnd turn={turn} session={session} live={live} now={now} />
        {turn.unseen ? <span className="self-start text-xs text-new-text">新</span> : null}
      </article>
    );
  }

  const blocks = mergeAdjacentTools(turn.blocks);
  return (
    <article className={cn("flex flex-col gap-4", appear && "motion-appear")}>
      {originNode ?? (hideWakePrompt ? null : <TurnStart turn={turn} />)}
      {blocks.map((block, index) => {
        if (block.kind === "tools") {
          return <ToolsBlockView key={block.id} calls={block.calls} activeBatchOpen={index === blocks.length - 1} />;
        }
        if (block.kind === "thinking") return <ThinkingStep key={block.id} block={block} />;
        if (block.kind === "subagent") return <SubagentStep key={block.id} block={block} />;
        return renderOutside(block);
      })}
      {workersNode}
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
  appear = false,
}: {
  text: string;
  attachments?: readonly AttachmentView[];
  label?: string;
  appear?: boolean;
}) {
  const { state, copy } = useCopy();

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
