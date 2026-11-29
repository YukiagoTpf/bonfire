// A conversation drawn as a chat (layout H's Fire Keeper, docs/layout.md 12.4):
// the user's words and the agent's replies as bubbles, a day or time line
// between them, the agent's tools folded into one line under its reply.
// The data is the same TurnView the agent timeline reads; only the
// drawing differs. Pure; tests in chat.test.ts.

import type { ProcessBlock } from "./process";
import type { AttachmentView, Block, HandoffView, ToolCall, ToolKind, TurnView } from "./types";

/** Above this gap inside one day, a time line: 「14:32」 (docs/layout.md 12.4). */
export const TIME_LINE_GAP_MS = 15 * 60_000;

/** What the agent's side of one turn holds, in order: bubbles and cards. */
export type ReplyPart =
  | { kind: "bubble"; id: string; text: string; streaming: boolean; wide: boolean }
  | { kind: "card"; block: Exclude<Block, { kind: "text" | "thinking" | "tools" | "subagent" | "workflow" | "interjection" }> }
  /** Words the user sent while it worked: a bubble on their side, in place. */
  | { kind: "interjection"; id: string; text: string; attachments?: AttachmentView[] };

export type ChatItem =
  | { kind: "line"; id: string; text: string }
  | { kind: "you"; id: string; text: string; attachments?: AttachmentView[] }
  /** Not the user's words: a wake-up, a background task. One small centred line. */
  | { kind: "cause"; id: string; text: string }
  /** A hub-tracked Fire Keeper handoff placed in the timeline by created_at_ms (docs/layout.md 12.7). */
  | { kind: "handoff"; id: string; handoff: HandoffView }
  | {
      kind: "reply";
      id: string;
      turnId: string;
      parts: ReplyPart[];
      /** The steps between, for the tool line and its list. */
      steps: ProcessBlock[];
      running: boolean;
      interruptedAt?: number;
    };

const pad = (n: number) => String(n).padStart(2, "0");
const WEEKDAY = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];

function dayStart(ms: number): number {
  const d = new Date(ms);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

/** 「今天」「昨天」, else 「11/24 周一」 (11.6). */
export function dayLabel(ms: number, now: number): string {
  const days = Math.round((dayStart(now) - dayStart(ms)) / 86_400_000);
  if (days === 0) return "今天";
  if (days === 1) return "昨天";
  const d = new Date(ms);
  return `${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${WEEKDAY[d.getDay()]}`;
}

function clockOf(ms: number): string {
  const d = new Date(ms);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** Code, a table or an image: the bubble takes the full width and scrolls them inside (docs/layout.md 12.4). */
export function isWide(markdown: string): boolean {
  return /^\s*(```|~~~)/mu.test(markdown) || /^\s*\|?.*\|\s*:?-{3,}/mu.test(markdown) || /!\[[^\]]*\]\(/u.test(markdown);
}

const isStep = (block: Block): block is ProcessBlock | Extract<Block, { kind: "workflow" }> =>
  block.kind === "thinking" || block.kind === "tools" || block.kind === "subagent" || block.kind === "workflow";

/**
 * The turns and hub-tracked handoffs as chat items, ordered by time with a day
 * line at each new day and a time line after a long gap (docs/layout.md 12.4, 12.7).
 */
export function chatItems(turns: TurnView[], now: number, handoffs: readonly HandoffView[] = []): ChatItem[] {
  const items: ChatItem[] = [];
  let last: number | undefined;
  const pushDateLine = (id: string, at: number) => {
    if (last === undefined || dayStart(at) !== dayStart(last)) items.push({ kind: "line", id: `day-${id}`, text: dayLabel(at, now) });
    else if (at - last >= TIME_LINE_GAP_MS) items.push({ kind: "line", id: `time-${id}`, text: clockOf(at) });
  };

  type Entry = { kind: "turn"; at: number; order: number; turn: TurnView } | { kind: "handoff"; at: number; order: number; handoff: HandoffView };
  const timeline: Entry[] = [
    ...turns.map((turn, order): Entry => ({ kind: "turn", at: turn.startedAt, order, turn })),
    ...handoffs.map((handoff, i): Entry => ({ kind: "handoff", at: handoff.createdAt, order: turns.length + i, handoff })),
  ].sort((a, b) => a.at - b.at || a.order - b.order);

  for (const entry of timeline) {
    if (entry.kind === "handoff") {
      const h = entry.handoff;
      pushDateLine(`handoff-${h.id}`, h.createdAt);
      last = h.createdAt;
      items.push({ kind: "handoff", id: `handoff-${h.id}`, handoff: h });
      continue;
    }
    const turn = entry.turn;
    const at = turn.startedAt;
    pushDateLine(turn.id, at);
    last = turn.endedAt ?? at;

    if (turn.cause === "you") items.push({ kind: "you", id: `you-${turn.id}`, text: turn.prompt, ...(turn.attachments?.length ? { attachments: turn.attachments } : {}) });
    else items.push({ kind: "cause", id: `cause-${turn.id}`, text: turn.prompt });

    const parts: ReplyPart[] = [];
    const steps: ProcessBlock[] = [];
    for (const block of turn.blocks) {
      if (block.kind === "text") parts.push({ kind: "bubble", id: block.id, text: block.text, streaming: Boolean(block.streaming), wide: isWide(block.text) });
      else if (block.kind === "interjection") parts.push({ kind: "interjection", id: block.id, text: block.text, ...(block.attachments?.length ? { attachments: block.attachments } : {}) });
      // Thinking is not shown in a chat; tools, subagents and workflows go to the tool line.
      else if (isStep(block)) {
        if (block.kind === "tools" || block.kind === "subagent") steps.push(block);
      } else parts.push({ kind: "card", block });
    }
    items.push({
      kind: "reply",
      id: `reply-${turn.id}`,
      turnId: turn.id,
      parts,
      steps,
      running: turn.state === "running",
      interruptedAt: turn.state === "interrupted" ? (turn.endedAt ?? turn.startedAt) : undefined,
    });
  }
  return items;
}

/** The kinds of thing a Fire Keeper does, in its own words (docs/layout.md 12.4). */
const DID: Record<ToolKind, (n: number) => string> = {
  read: (n) => `查了 ${n} 个文件`,
  search: (n) => `搜了 ${n} 次`,
  web: (n) => `看了 ${n} 个网页`,
  edit: (n) => `记了 ${n} 条`,
  run: (n) => `跑了 ${n} 条命令`,
  agent: (n) => `找了 ${n} 个帮手`,
  tasks: () => "更新了待办",
  other: (n) => `用了 ${n} 次工具`,
};

const MAX_KINDS = 3;

export interface ToolLine {
  /** 「查了 3 个文件 · 记了 1 条」, three kinds at most, then 「等 5 件」. */
  text: string;
  failed: number;
}

/** The tool line under a reply; none when the reply used no tools. */
export function toolLine(steps: ProcessBlock[]): ToolLine | undefined {
  const calls: ToolCall[] = steps.flatMap((s) => (s.kind === "tools" ? s.calls : s.kind === "subagent" ? [{ id: s.id, kind: "agent" as const, summary: s.task, failed: s.state === "failed" }] : []));
  if (calls.length === 0) return undefined;
  const counts = new Map<ToolKind, number>();
  for (const call of calls) counts.set(call.kind, (counts.get(call.kind) ?? 0) + 1);
  const kinds = [...counts.entries()];
  const shown = kinds.slice(0, MAX_KINDS).map(([kind, n]) => DID[kind](n));
  const rest = kinds.slice(MAX_KINDS).reduce((n, [, c]) => n + c, 0);
  if (rest) shown.push(`等 ${rest} 件`);
  return { text: shown.join(" · "), failed: calls.filter((c) => c.failed).length };
}

const DOING: Record<ToolKind, string> = {
  read: "在查",
  search: "在搜",
  web: "在看网页",
  edit: "在记",
  run: "在跑命令",
  agent: "在找帮手",
  tasks: "在看待办",
  other: "在忙",
};

/**
 * What a running reply is doing, in the Fire Keeper's words (docs/layout.md 12.4):
 * 「在想」「在查」「正在写」, and since when, for its one spinner line.
 */
export function doingNow(turn: TurnView): { text: string; since?: number } {
  for (let i = turn.blocks.length - 1; i >= 0; i--) {
    const block = turn.blocks[i];
    if (!block) continue;
    if (block.kind === "text" && block.streaming) return { text: "正在写" };
    if (block.kind === "tools") {
      const call = block.calls.findLast((c) => c.running);
      if (call) return { text: DOING[call.kind], since: call.startedAt };
    }
    if (block.kind === "subagent" && block.state === "running") return { text: DOING.agent };
  }
  return { text: "在想" };
}
