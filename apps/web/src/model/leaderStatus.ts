// What a Leader is doing now, in one line's worth of parts, for the rows
// and tiles of every layout (LeaderStatusLine). Pure; tests in
// leaderStatus.test.ts.

import type { CardTime } from "./cards";
import type { SessionView } from "./types";

export interface LeaderStatus {
  /** What it is on: the running step while it works, else its brief's now; its latest step when nothing else says. */
  doing: string;
  /** Its latest step (proto recent), when it differs from `doing`: for a second, live line. */
  recent?: string;
  /** To-dos done of all; unset when it keeps none. */
  todos?: { done: number; total: number };
  /** Lines changed so far; unset when nothing changed. */
  lines?: { added: number; removed: number };
  /** While it works: how long this turn runs; else how long since it last moved. */
  time: CardTime;
  /** Its Workers and how many failed; unset when it has none. */
  workers?: { total: number; failed: number };
}

export function leaderStatus(s: SessionView, now: number): LeaderStatus {
  const working = s.attention === "working";
  const latest = s.recent?.at(-1);
  const doing = (working ? (s.activity ?? s.brief?.now) : s.brief?.now) ?? latest ?? "";
  const todos = s.todos?.length ? { done: s.todos.filter((t) => t.status === "done").length, total: s.todos.length } : undefined;
  const added = s.linesAdded ?? 0;
  const removed = s.linesRemoved ?? 0;
  const workers = s.workers && s.workers.total > 0 ? { total: s.workers.total, failed: s.workers.failed } : undefined;
  return {
    doing,
    recent: latest && latest !== doing ? latest : undefined,
    todos,
    lines: added || removed ? { added, removed } : undefined,
    time: working ? { since: s.turnStartedAt ?? s.startedAt, now, style: "for" } : { since: s.updatedAt, now, style: "ago" },
    workers,
  };
}

/** The parts read out as one sentence (the line itself is mostly numbers). */
export function leaderStatusSpoken(status: LeaderStatus, parts: ReadonlySet<LeaderStatusPart>): string {
  const out: string[] = [];
  if (parts.has("doing") && status.doing) out.push(status.doing);
  if (parts.has("todos") && status.todos) out.push(`待办做完 ${status.todos.done} 项，共 ${status.todos.total} 项`);
  if (parts.has("lines") && status.lines) out.push(`加了 ${status.lines.added} 行，删了 ${status.lines.removed} 行`);
  if (parts.has("workers") && status.workers) out.push(`${status.workers.total} 个 Worker${status.workers.failed ? `，${status.workers.failed} 个出错` : ""}`);
  return out.join("，");
}

export type LeaderStatusPart = "doing" | "todos" | "lines" | "time" | "workers";
export const ALL_LEADER_STATUS_PARTS: readonly LeaderStatusPart[] = ["doing", "todos", "lines", "time", "workers"];
