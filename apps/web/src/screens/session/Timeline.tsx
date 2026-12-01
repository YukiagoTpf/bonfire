import { useState } from "react";

import { currentActivity } from "@/model/activity";
import { clock, duration, elapsed } from "@/model/format";
import { useNames } from "@/model/names";
import { segments } from "@/model/process";
import { groupThings, openByDefault, resultLines, type Thing } from "@/model/things";
import type { Resolution } from "@/model/transport";
import type { Block, Role, TurnCause, TurnView } from "@/model/types";
import { Disclosure } from "@/ui/Disclosure";
import { Elapsed } from "@/ui/Elapsed";
import { BackgroundTaskIcon, ContinuesIcon, TeamIcon, WakeIcon, type Icon } from "@/ui/icons";
import { LazyMarkdown } from "@/ui/LazyMarkdown";
import { Notice } from "@/ui/Notice";
import { Spinner } from "@/ui/Spinner";

import { InlineLeader } from "./LeaderEntry";
import { InteractionCard } from "./InteractionCard";
import { MediaBlock } from "./MediaBlock";
import { RawNotice } from "./RawNotice";
import { ProcessGroup, WorkflowProgress } from "./ToolCalls";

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

function timeRange(thing: Thing): string {
  if (thing.running) return `${clock(thing.startedAt)} 起`;
  return thing.endedAt ? `${clock(thing.startedAt)}–${clock(thing.endedAt)}` : clock(thing.startedAt);
}

/**
 * The conversation as things that happened (docs/layout.md 11.3): the last
 * two open, the rest one block each with up to three result lines.
 *
 * While the agent works, one line at the end of the running turn says what
 * it does; it is the page's only spinner (ui-guidelines 9.7). When that
 * thing is folded, the spinner sits on its title instead.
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
    <ol className="flex flex-col gap-3">
      {things.map((thing) => {
        const open = toggled[thing.id] ?? defaults.has(thing.id);
        const { lines, more } = resultLines(thing);
        return (
          <li key={thing.id} className="flex flex-col gap-1">
            <Disclosure
              look="row"
              open={open}
              onOpenChange={(next) => setToggled((t) => ({ ...t, [thing.id]: next }))}
              summary={
                <>
                  <span className="min-w-0 flex-1 truncate">{thing.title}</span>
                  {thing.running && live && !open ? <Spinner size="sm" label="工作中" /> : null}
                  <span className="shrink-0 font-mono text-xs text-secondary">{timeRange(thing)}</span>
                </>
              }
            >
              <div className="flex flex-col gap-3 pt-2 pb-1">
                {thing.turns.map((turn) => (
                  <TurnBody key={turn.id} turn={turn} live={live} now={now} onRespond={onRespond} onOpenSession={onOpenSession} />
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
                {/* oxlint-disable-next-line bonfire/spacing-scale -- 20 px indent of 「还有 N 条」: off the 2.4 scale; moving it changes the layout, so it waits for a decision */}
                {more ? <li className="pl-5 text-xs text-tertiary">还有 {more} 条</li> : null}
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
  live,
  now,
  onRespond,
  onOpenSession,
}: {
  turn: TurnView;
  live: boolean;
  now: number;
  onRespond: (id: string, r: Resolution) => Promise<void>;
  onOpenSession?: (id: string) => void;
}) {
  return (
    <article className="flex flex-col gap-2">
      <TurnStart turn={turn} />
      {segments(turn.blocks).map((segment) =>
        segment.kind === "process" ? (
          <ProcessGroup key={segment.id} blocks={segment.blocks} />
        ) : (
          <BlockView key={segment.block.id} block={segment.block} onRespond={onRespond} onOpenSession={onOpenSession} />
        ),
      )}
      <TurnEnd turn={turn} live={live} now={now} />
      {turn.unseen ? <span className="self-start text-xs text-new-text">新</span> : null}
    </article>
  );
}

/** Over a minute: the turn's own time, after the step's. */
const turnTotal = (ms: number) => (ms >= 60_000 ? `这一轮 ${duration(ms)}` : "");

/**
 * The turn's last line. Running: a spinner and what it does now (「跑
 * `npm test` · 12 秒」), the step's time by the second and, past a
 * minute, the turn's (ui-guidelines 9.7). Interrupted: when, in secondary
 * words; the user stopped it, so it is not an error (5.5).
 */
function TurnEnd({ turn, live, now }: { turn: TurnView; live: boolean; now: number }) {
  if (turn.state === "interrupted") {
    return <p className="text-xs text-secondary">已中断 · {clock(turn.endedAt ?? turn.startedAt)}</p>;
  }
  if (turn.state !== "running" || !live) return null;
  const activity = currentActivity(turn);
  return (
    <p className="flex min-h-6 min-w-0 items-center gap-2 text-xs text-secondary">
      <Spinner size="sm" />
      <span className="min-w-0 truncate">
        {activity.verb}
        {activity.subject ? <span className="ml-1 font-mono">{activity.subject}</span> : null}
      </span>
      {activity.since !== undefined ? (
        <span className="shrink-0">
          · <Elapsed since={activity.since} now={now} format={elapsed} />
        </span>
      ) : null}
      <span className="ml-auto shrink-0">
        <Elapsed since={turn.startedAt} now={now} every="minute" format={turnTotal} />
      </span>
    </p>
  );
}

function TurnStart({ turn }: { turn: TurnView }) {
  if (turn.cause === "you") {
    const files = turn.attachments ?? [];
    if (files.length === 0) {
      return (
        // oxlint-disable-next-line bonfire/spacing-scale -- 48 px left of the user's message: off the 2.4 scale; moving it changes the layout, so it waits for a decision
        <div className="ml-12 self-end rounded-xl bg-selected px-3 py-2 text-sm whitespace-pre-wrap text-text select-text">{turn.prompt}</div>
      );
    }
    return (
      // oxlint-disable-next-line bonfire/spacing-scale -- 48 px left of the user's message: off the 2.4 scale; moving it changes the layout, so it waits for a decision
      <div className="ml-12 flex flex-col items-end gap-1.5 self-end">
        <MediaBlock files={files} align="end" />
        {turn.prompt ? (
          <div className="rounded-xl bg-selected px-3 py-2 text-sm whitespace-pre-wrap text-text select-text">{turn.prompt}</div>
        ) : null}
      </div>
    );
  }
  if (turn.cause === "team") {
    return <TeamWords texts={[turn.prompt]} />;
  }
  return (
    <p className="flex items-center gap-1.5 text-xs text-secondary">
      <CauseMark cause={turn.cause} />
      {turn.prompt}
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
      <div className="ml-2 flex flex-col gap-1.5 border-l border-border py-1 pl-4">
        {texts.map((text) => (
          <p key={text} className="text-xs whitespace-pre-wrap text-secondary select-text">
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
          <LazyMarkdown>{block.text}</LazyMarkdown>
        </div>
      );
    // Folded into one process line by segments(); here only if one comes alone.
    case "thinking":
    case "tools":
    case "subagent":
      return <ProcessGroup blocks={[block]} />;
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
      return (
        // oxlint-disable-next-line bonfire/spacing-scale -- 48 px left of a message sent mid-turn: off the 2.4 scale; moving it changes the layout, so it waits for a decision
        <div className="ml-12 flex flex-col items-end gap-1 self-end">
          <span className="text-xs text-secondary">中途补充</span>
          {block.attachments?.length ? <MediaBlock files={block.attachments} align="end" /> : null}
          {block.text ? <span className="rounded-xl bg-selected px-3 py-1.5 text-sm whitespace-pre-wrap select-text">{block.text}</span> : null}
        </div>
      );
    case "team":
      return <TeamWords texts={block.texts} />;
    case "leader":
      return <InlineLeader sessionId={block.sessionId} onOpen={onOpenSession} />;
    // Drawn as a card in a chat (ChatTimeline); here, where it went, in one line.
    case "handoff":
      return (
        <p className="text-xs text-secondary">
          {block.sentAt ? "已交给" : "要交给"} {block.project}：{block.text}
        </p>
      );
  }
}
