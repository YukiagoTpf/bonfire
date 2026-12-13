import type { ReactNode } from "react";

import { chatItems, doingNow, toolLine, type ChatItem, type ReplyPart } from "@/model/chat";
import { clock } from "@/model/format";
import { mergeAdjacentTools } from "@/model/process";
import type { OutgoingMessage } from "@/model/outgoingMessages";
import type { Resolution } from "@/model/transport";
import type { AttachmentView, HandoffView, SessionView, TurnView } from "@/model/types";
import { ThinkingLine } from "@/ui/agent";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { InterjectIcon } from "@/ui/icons";
import { LazyMarkdown } from "@/ui/LazyMarkdown";
import { Notice } from "@/ui/Notice";

import { HandoffCard, handoffFromBlock } from "./HandoffCard";
import { InlineLeader } from "./LeaderEntry";
import { InteractionCard } from "./InteractionCard";
import { MediaBlock } from "./MediaBlock";
import { OutgoingBubble } from "./OutgoingBubble";
import { PortChips } from "./PortChips";
import { RawNotice } from "./RawNotice";
import { ProcessFold, SessionCwdProvider } from "./ToolCalls";

/**
 * The conversation as a chat (layout H's Fire Keeper, docs/layout.md 12.4): the
 * user's words in soft neutral bubbles on the right, the agent's prose directly
 * in the reading column with a quiet Fire Keeper mark beside the opening line;
 * a day line, or a time line after a long gap, instead of times on messages.
 * Tools fold into one quiet line under the reply that opens into a flat well.
 */
export function ChatTimeline({
  turns,
  outgoing,
  handoffs,
  session,
  cwd,
  readOnly,
  live,
  now,
  onRespond,
  onOpenSession,
  onOpenProject,
  onRetryOutgoing,
  onOpenTerminal,
}: {
  turns: TurnView[];
  /** Optimistic local user bubbles for in-flight or unconfirmed sends. */
  outgoing?: readonly OutgoingMessage[];
  handoffs?: readonly HandoffView[];
  session?: SessionView;
  cwd?: string;
  readOnly?: boolean;
  live: boolean;
  now: number;
  onRespond: (interactionId: string, resolution: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
  onRetryOutgoing?: (localId: string) => void;
  onOpenTerminal?: () => void;
}) {
  const items = chatItems(turns, now, handoffs);
  // One live line per chat: only the newest running turn says what the agent does (design-system 6).
  const liveTurnId = live ? turns.findLast((t) => t.state === "running")?.id : undefined;
  return (
    <SessionCwdProvider cwd={cwd}>
      <ol aria-label="对话" className="@container flex flex-col gap-6">
        {items.map((item) => (
          <li key={item.id} className="motion-appear flex flex-col">
            <ChatRow
              item={item}
              turn={item.kind === "reply" ? turns.find((t) => t.id === item.turnId) : undefined}
              session={session}
              live={item.kind === "reply" && item.turnId === liveTurnId}
              readOnly={readOnly}
              now={now}
              onRespond={onRespond}
              onOpenSession={onOpenSession}
              onOpenProject={onOpenProject}
              onOpenTerminal={onOpenTerminal}
            />
          </li>
        ))}
        {outgoing?.map((item) => (
          <li key={item.localId} className="motion-appear flex flex-col">
            <OutgoingBubble message={item} chat onRetry={onRetryOutgoing} onOpenTerminal={onOpenTerminal} />
          </li>
        ))}
      </ol>
    </SessionCwdProvider>
  );
}

function ChatRow({
  item,
  readOnly,
  turn,
  session,
  live,
  now,
  onRespond,
  onOpenSession,
  onOpenProject,
  onOpenTerminal,
}: {
  item: ChatItem;
  readOnly?: boolean;
  turn?: TurnView;
  session?: SessionView;
  live: boolean;
  now: number;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
  onOpenTerminal?: () => void;
}) {
  switch (item.kind) {
    case "line":
      return <p className="py-1 text-center text-xs text-tertiary tabular-nums">{item.text}</p>;
    case "cause":
      return <p className="py-1 text-center text-xs text-tertiary">{item.text}</p>;
    case "you":
      return <YourBubble text={item.text} attachments={item.attachments} />;
    case "handoff":
      return (
        <AgentRow avatar={false}>
          <div className="min-w-0 flex-1">
            <HandoffCard handoff={item.handoff} readOnly={readOnly} appear={false} onOpenSession={onOpenSession} onOpenProject={onOpenProject} />
          </div>
        </AgentRow>
      );
    case "reply":
      return turn ? (
        <Reply
          item={item}
          turn={turn}
          session={session}
          live={live}
          now={now}
          onRespond={onRespond}
          onOpenSession={onOpenSession}
          onOpenProject={onOpenProject}
          onOpenTerminal={onOpenTerminal}
        />
      ) : null;
  }
}

/** Yours: right-aligned soft grey bubble, radius 18, max 75% width. */
function YourBubble({
  text,
  attachments,
  interjection = false,
}: {
  text: string;
  attachments?: AttachmentView[];
  interjection?: boolean;
}) {
  return (
    <div className="flex justify-end">
      <div className="flex min-w-0 max-w-3/4 flex-col items-end gap-1.5">
        {interjection ? (
          <span className="inline-flex items-center gap-1 text-xs text-tertiary">
            <InterjectIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
            <span>中途补充</span>
          </span>
        ) : null}
        {attachments?.length ? <MediaBlock files={attachments} align="end" /> : null}
        {text ? (
          <p className="min-w-0 rounded-bubble bg-bubble-out px-4 py-2 text-md break-words whitespace-pre-wrap text-text select-text">{text}</p>
        ) : null}
      </div>
    </div>
  );
}

/** One block of the agent's side: quiet xs avatar aligned to the top line, plain prose across the reading column. */
function AgentRow({ avatar, children }: { avatar: boolean; children: ReactNode }) {
  return (
    <div className="flex items-start gap-3">
      <span className="mt-0.5 flex w-5 shrink-0 justify-center">{avatar ? <FireKeeperAvatar size="xs" /> : null}</span>
      <div className="flex min-w-0 flex-1">{children}</div>
    </div>
  );
}

function AgentBubble({ text, streaming }: { text: string; streaming: boolean }) {
  return (
    <div aria-busy={streaming || undefined} className="min-w-0 flex-1">
      <LazyMarkdown streaming={streaming}>{text}</LazyMarkdown>
    </div>
  );
}

/** 「在想」「在查 · 3 秒」「正在写」, backed by `ThinkingLine` (`OrbitSpinner`, design-system 6). */
function Doing({ turn, now }: { turn: TurnView; now: number }) {
  const doing = doingNow(turn);
  return <ThinkingLine state="live" stage={doing.text} since={doing.since} now={now} />;
}

function ReplyPortRow({ children }: { children: ReactNode }) {
  return <AgentRow avatar={false}>{children}</AgentRow>;
}

function Reply({
  item,
  turn,
  session,
  live,
  now,
  onRespond,
  onOpenSession,
  onOpenProject,
  onOpenTerminal,
}: {
  item: Extract<ChatItem, { kind: "reply" }>;
  turn: TurnView;
  session?: SessionView;
  live: boolean;
  now: number;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
  onOpenTerminal?: () => void;
}) {
  const working = item.running && live;
  const bubbles = item.parts.filter((p): p is Extract<ReplyPart, { kind: "bubble" }> => p.kind === "bubble" && Boolean(p.text));
  const firstBubble = bubbles[0];
  const lastBubble = bubbles.at(-1);
  // No words yet: spinner and status directly in the reading column.
  const waitingForWords = working && bubbles.length === 0;
  const finished = turn.state !== "running";
  const durationMs =
    finished && turn.endedAt !== undefined && turn.endedAt > turn.startedAt ? turn.endedAt - turn.startedAt : undefined;
  const tools = working ? undefined : toolLine(item.steps, durationMs);
  const processAvatar = item.parts.length === 0 && !working && item.interruptedAt === undefined;

  return (
    <div className="flex flex-col gap-2">
      {item.parts.map((part, index) => (
        <Part
          key={partKey(part, index)}
          part={part}
          first={part === firstBubble}
          onRespond={onRespond}
          onOpenSession={onOpenSession}
          onOpenProject={onOpenProject}
          onOpenTerminal={onOpenTerminal}
        />
      ))}
      {lastBubble && session ? (
        <PortChips
          session={session}
          text={lastBubble.text}
          streaming={lastBubble.streaming}
          Wrapper={ReplyPortRow}
        />
      ) : null}
      {waitingForWords ? (
        <AgentRow avatar>
          <Doing turn={turn} now={now} />
        </AgentRow>
      ) : working ? (
        <AgentRow avatar={false}>
          <Doing turn={turn} now={now} />
        </AgentRow>
      ) : null}
      {item.interruptedAt !== undefined ? (
        <AgentRow avatar={false}>
          <p className="text-xs text-tertiary tabular-nums">已中断 · {clock(item.interruptedAt)}</p>
        </AgentRow>
      ) : null}
      {tools ? (
        <AgentRow avatar={processAvatar}>
          <div className="min-w-0 flex-1">
            <ProcessFold
              blocks={mergeAdjacentTools(item.steps)}
              durationMs={durationMs}
              autoOpen={finished && bubbles.length === 0}
              activeBatchOpen={!finished}
            />
          </div>
        </AgentRow>
      ) : null}
    </div>
  );
}

const partKey = (part: ReplyPart, index: number) => (part.kind === "card" ? part.block.id : part.kind === "bubble" || part.kind === "interjection" ? part.id : String(index));

function Part({
  part,
  first,
  onRespond,
  onOpenSession,
  onOpenProject,
  onOpenTerminal,
}: {
  part: ReplyPart;
  first: boolean;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
  onOpenTerminal?: () => void;
}) {
  switch (part.kind) {
    case "bubble":
      return part.text ? (
        <AgentRow avatar={first}>
          <AgentBubble text={part.text} streaming={part.streaming} />
        </AgentRow>
      ) : null;
    case "interjection":
      return (
        <div className="motion-appear py-1.5">
          <YourBubble text={part.text} attachments={part.attachments} interjection />
        </div>
      );
    case "card": {
      const block = part.block;
      let card: ReactNode = null;
      if (block.kind === "handoff") card = <HandoffCard handoff={handoffFromBlock(block)} onOpenSession={onOpenSession} onOpenProject={onOpenProject} />;
      else if (block.kind === "interaction") card = <InteractionCard interaction={block.interaction} onOpenTerminal={onOpenTerminal} onRespond={(r) => onRespond(block.interaction.id, r)} />;
      else if (block.kind === "notice") card = <Notice tone={block.tone}>{block.text}</Notice>;
      else if (block.kind === "rawNotice") card = <RawNotice {...block} />;
      else if (block.kind === "files") card = <MediaBlock files={block.files} />;
      else if (block.kind === "leader") card = <InlineLeader sessionId={block.sessionId} onOpen={onOpenSession} />;
      if (!card) return null;
      return (
        <div className="py-1.5">
          <AgentRow avatar={false}>
            <div className="min-w-0 flex-1">{card}</div>
          </AgentRow>
        </div>
      );
    }
  }
}
