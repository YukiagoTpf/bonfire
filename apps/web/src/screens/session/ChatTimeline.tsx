import type { ReactNode } from "react";

import { chatItems, doingNow, toolLine, type ChatItem, type ReplyPart } from "@/model/chat";
import { clock, elapsed } from "@/model/format";
import type { Resolution } from "@/model/transport";
import type { AttachmentView, HandoffView, TurnView } from "@/model/types";
import { cn } from "@/ui/cn";
import { Disclosure } from "@/ui/Disclosure";
import { Elapsed } from "@/ui/Elapsed";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AlertIcon } from "@/ui/icons";
import { LazyMarkdown } from "@/ui/LazyMarkdown";
import { Notice } from "@/ui/Notice";
import { Spinner } from "@/ui/Spinner";

import { HandoffCard, handoffFromBlock } from "./HandoffCard";
import { InlineLeader } from "./LeaderEntry";
import { InteractionCard } from "./InteractionCard";
import { MediaBlock } from "./MediaBlock";
import { RawNotice } from "./RawNotice";
import { ProcessSteps } from "./ToolCalls";

/**
 * The conversation as a chat (layout H's Fire Keeper, docs/layout.md 12.4): the
 * user's words in bubbles on the right, the agent's in bubbles on the left
 * with the bonfire beside the last of each reply; a day line, or a time
 * line after a long gap, instead of times on the bubbles. No turn blocks,
 * time ranges or thinking: the tools are one small line under the reply
 * (「查了 3 个文件 · 记了 1 条」) that opens in place. A handoff to a Smith
 * is its own card (HandoffCard).
 *
 * While it works: an empty bubble with the page's one spinner and what it
 * does (9.7); once words come they arrive as they come (9.4), and the
 * spinner moves to one line under them. Interrupted: 「已中断 · 14:32」.
 */
export function ChatTimeline({
  turns,
  handoffs,
  readOnly,
  live,
  now,
  onRespond,
  onOpenSession,
  onOpenProject,
}: {
  turns: TurnView[];
  handoffs?: readonly HandoffView[];
  readOnly?: boolean;
  live: boolean;
  now: number;
  onRespond: (interactionId: string, resolution: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
}) {
  const items = chatItems(turns, now, handoffs);
  return (
    // A size container: on a wide column bubbles stop at 80% of it (docs/layout.md 12.4).
    <ol aria-label="对话" className="@container flex flex-col gap-4">
      {items.map((item) => (
        <li key={item.id} className="motion-appear flex flex-col">
          <ChatRow
            item={item}
            turn={item.kind === "reply" ? turns.find((t) => t.id === item.turnId) : undefined}
            live={live}
            readOnly={readOnly}
            now={now}
            onRespond={onRespond}
            onOpenSession={onOpenSession}
            onOpenProject={onOpenProject}
          />
        </li>
      ))}
    </ol>
  );
}

function ChatRow({
  item,
  readOnly,
  turn,
  live,
  now,
  onRespond,
  onOpenSession,
  onOpenProject,
}: {
  item: ChatItem;
  readOnly?: boolean;
  turn?: TurnView;
  live: boolean;
  now: number;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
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
      return turn ? <Reply item={item} turn={turn} live={live} now={now} onRespond={onRespond} onOpenSession={onOpenSession} onOpenProject={onOpenProject} /> : null;
  }
}

/** Yours: on the right; the row's width less 56 at most, 80% on a wide column. */
function YourBubble({ text, attachments, tail = true }: { text: string; attachments?: AttachmentView[]; tail?: boolean }) {
  return (
    <div className="flex justify-end">
      <span aria-hidden className="w-14 shrink-0 @2xl:w-1/5" />
      <div className="flex min-w-0 flex-col items-end gap-1.5">
        {attachments?.length ? <MediaBlock files={attachments} align="end" /> : null}
        {text ? (
          <p className={cn("min-w-0 rounded-bubble bg-bubble-out px-4 py-2 text-md break-words whitespace-pre-wrap text-text select-text", tail && "rounded-br-sm")}>{text}</p>
        ) : null}
      </div>
    </div>
  );
}

/** One line of the agent's side: the avatar's place (the Fire Keeper avatar on the last bubble), then the content. */
function AgentRow({ avatar, children }: { avatar: boolean; children: ReactNode }) {
  return (
    <div className="flex items-end gap-2">
      <span className="flex w-7 shrink-0 justify-center">{avatar ? <FireKeeperAvatar size="sm" /> : null}</span>
      <div className="flex min-w-0 flex-1">{children}</div>
      <span aria-hidden className="hidden shrink-0 @2xl:block @2xl:w-1/6" />
    </div>
  );
}

function AgentBubble({ text, streaming, wide, tail }: { text: string; streaming: boolean; wide: boolean; tail: boolean }) {
  return (
    <div aria-busy={streaming || undefined} className={cn("min-w-0 rounded-bubble bg-bubble-in px-4 py-2", wide ? "w-full" : "w-fit max-w-full", tail && "rounded-bl-sm")}>
      <LazyMarkdown>{text}</LazyMarkdown>
    </div>
  );
}

/** 「在想」「在查 · 3 秒」「正在写」, with the page's one spinner (9.7). */
function Doing({ turn, now }: { turn: TurnView; now: number }) {
  const doing = doingNow(turn);
  return (
    <span className="flex h-6 min-w-0 items-center gap-2 text-sm text-secondary">
      <Spinner size="sm" />
      <span className="min-w-0 truncate">{doing.text}</span>
      {doing.since !== undefined ? (
        <span className="shrink-0 text-xs text-tertiary tabular-nums">
          · <Elapsed since={doing.since} now={now} format={elapsed} />
        </span>
      ) : null}
    </span>
  );
}

function Reply({
  item,
  turn,
  live,
  now,
  onRespond,
  onOpenSession,
  onOpenProject,
}: {
  item: Extract<ChatItem, { kind: "reply" }>;
  turn: TurnView;
  live: boolean;
  now: number;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
}) {
  const working = item.running && live;
  const bubbles = item.parts.filter((p) => p.kind === "bubble");
  const lastBubble = bubbles.at(-1);
  // No words yet: an empty bubble holds the spinner and what it does.
  const waitingForWords = working && !bubbles.some((b) => b.text);
  const tools = working ? undefined : toolLine(item.steps);

  return (
    <div className="flex flex-col gap-1.5">
      {item.parts.map((part, index) => (
        <Part key={partKey(part, index)} part={part} last={part === lastBubble && !waitingForWords} onRespond={onRespond} onOpenSession={onOpenSession} onOpenProject={onOpenProject} />
      ))}
      {waitingForWords ? (
        <AgentRow avatar>
          <div className="rounded-bubble rounded-bl-sm bg-bubble-in px-4 py-2">
            <Doing turn={turn} now={now} />
          </div>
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
        <AgentRow avatar={false}>
          <ToolLine text={tools.text} failed={tools.failed} steps={item.steps} />
        </AgentRow>
      ) : null}
    </div>
  );
}

const partKey = (part: ReplyPart, index: number) => (part.kind === "card" ? part.block.id : part.kind === "bubble" || part.kind === "interjection" ? part.id : String(index));

function Part({
  part,
  last,
  onRespond,
  onOpenSession,
  onOpenProject,
}: {
  part: ReplyPart;
  last: boolean;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
}) {
  switch (part.kind) {
    case "bubble":
      // A text block not started yet draws nothing (the spinner's bubble stands for it).
      return part.text ? (
        <AgentRow avatar={last}>
          <AgentBubble text={part.text} streaming={part.streaming} wide={part.wide} tail={last} />
        </AgentRow>
      ) : null;
    case "interjection":
      return (
        <div className="motion-appear py-1.5">
          <YourBubble text={part.text} attachments={part.attachments} />
        </div>
      );
    case "card": {
      const block = part.block;
      let card: ReactNode = null;
      if (block.kind === "handoff") card = <HandoffCard handoff={handoffFromBlock(block)} onOpenSession={onOpenSession} onOpenProject={onOpenProject} />;
      else if (block.kind === "interaction") card = <InteractionCard interaction={block.interaction} onRespond={(r) => onRespond(block.interaction.id, r)} />;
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

/** 「查了 3 个文件 · 记了 1 条」: small and quiet; opens in place to every step; a red mark when one failed (7.9). */
function ToolLine({ text, failed, steps }: { text: string; failed: number; steps: Extract<ChatItem, { kind: "reply" }>["steps"] }) {
  return (
    <div className="min-w-0 flex-1">
      <Disclosure
        summary={
          <>
            {failed ? <AlertIcon aria-hidden className="size-3.5 shrink-0 text-danger" /> : null}
            <span className="min-w-0 truncate">{text}</span>
            {failed ? <span className="shrink-0 text-xs text-danger">· {failed} 个出错</span> : null}
          </>
        }
      >
        <ProcessSteps blocks={steps} />
      </Disclosure>
    </div>
  );
}
