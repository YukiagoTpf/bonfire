// Grouping and ordering the screens share. In the real client the hub
// computes most of this (docs/redesign.md section 11.2); these stand in for
// it on fixtures and stay pure so they can be tested.

import { NAMES } from "./names";
import { ATTENTION_RANK, ATTENTION_WORD } from "./words";
import type { HubSnapshot, SessionView, TaskView } from "./types";

export function byAttention(a: SessionView, b: SessionView): number {
  return ATTENTION_RANK[a.attention] - ATTENTION_RANK[b.attention] || b.updatedAt - a.updatedAt;
}

/** On the lists: not ended, not archived, not a worker its Leader looks after, not the Fire Keeper. */
export function isListed(s: SessionView): boolean {
  return !s.ended && s.attention !== "archived" && s.role !== "worker" && s.role !== "super";
}

export function sessionById(snapshot: HubSnapshot, id: string | undefined): SessionView | undefined {
  return id ? snapshot.sessions.find((s) => s.id === id) : undefined;
}

export function taskById(snapshot: HubSnapshot, id: string | undefined): TaskView | undefined {
  return id ? snapshot.tasks.find((t) => t.id === id) : undefined;
}

export function projectKeepers(snapshot: HubSnapshot, project: string): SessionView[] {
  return snapshot.sessions.filter((s) => s.project === project && s.role === "keeper" && !s.ended);
}

export function workersOf(snapshot: HubSnapshot, leaderId: string): SessionView[] {
  return snapshot.sessions.filter((s) => s.parentId === leaderId && s.role === "worker").sort(byAttention);
}

/** A session's name on lists: the brief's goal, else its title (docs/layout.md 11.1). */
export function sessionName(s: SessionView): string {
  if (s.role === "super") return NAMES.superAgent;
  if (s.role === "keeper") return NAMES.keeper(s.project);
  return s.brief?.goal || s.title;
}

export interface LeaderGroup {
  project: string;
  leaders: SessionView[];
}

export interface KeeperHome {
  superAgent?: SessionView;
  /** Keepers and Leaders asking (theirs or passed up), and solo sessions waiting. */
  waiting: SessionView[];
  keepers: SessionView[];
  /** Leaders not done and not waiting (those are in waiting), by project. */
  leaderGroups: LeaderGroup[];
  /** 独行 that are not waiting. */
  solo: SessionView[];
}

const live = (s: SessionView) => !s.ended && s.attention !== "archived";
const started = (s: SessionView) => s.turnStartedAt ?? s.startedAt;
const since = (a: SessionView, b: SessionView) => (a.escalation?.at ?? a.updatedAt) - (b.escalation?.at ?? b.updatedAt);

/**
 * The home page from top to bottom. Workers never appear: what they need
 * from the user comes up through their Leader. A waiting Leader is listed
 * once, among those that ask, not again in its project's group (ui-guidelines 0.4).
 */
export function keeperHome(snapshot: HubSnapshot): KeeperHome {
  const sessions = snapshot.sessions.filter(live);
  // By project, the pinned first, then by computer: never by state, so a row stays put (ui-guidelines 7.10).
  const pinned = new Set(snapshot.projects.filter((p) => p.pinned).map((p) => p.id));
  const keepers = sessions
    .filter((s) => s.role === "keeper")
    .sort((a, b) => Number(pinned.has(b.project)) - Number(pinned.has(a.project)) || a.project.localeCompare(b.project) || a.machine.localeCompare(b.machine));
  const leaders = sessions.filter((s) => s.role === "leader");
  const solo = sessions.filter((s) => s.role === "solo");
  // The team's questions first, then solo sessions; the longest waiting first.
  const waiting = [
    ...[...keepers, ...leaders].filter((s) => s.attention === "waiting").sort(since),
    ...solo.filter((s) => s.attention === "waiting").sort(since),
  ];
  const groups = new Map<string, SessionView[]>();
  for (const leader of leaders.filter((s) => s.attention !== "waiting")) {
    groups.set(leader.project, [...(groups.get(leader.project) ?? []), leader]);
  }
  return {
    superAgent: sessions.find((s) => s.role === "super"),
    waiting,
    keepers,
    leaderGroups: [...groups]
      .map(([project, list]) => ({ project, leaders: list.sort((a, b) => byAttention(a, b) || started(a) - started(b)) }))
      .sort((a, b) => a.project.localeCompare(b.project)),
    solo: solo.filter((s) => s.attention !== "waiting").sort(byAttention),
  };
}

/** A Keeper's Leaders that are not done, waiting first. */
export function leadersOf(snapshot: HubSnapshot, keeperId: string): SessionView[] {
  return snapshot.sessions.filter((s) => s.parentId === keeperId && s.role === "leader" && live(s)).sort(byAttention);
}

/** Where a Keeper runs, when its project has more than one: the words that tell them apart (ui-guidelines 7.7). */
export function keeperWhere(snapshot: HubSnapshot, keeper: SessionView): string | undefined {
  const same = snapshot.sessions.filter((s) => s.role === "keeper" && s.project === keeper.project && live(s));
  return same.length > 1 ? keeper.machine : undefined;
}

/**
 * A Keeper's state in one sentence, the most pressing first (docs/layout.md
 * 11.2): 要你回答 (with how many Leaders work), then Leaders at work, then
 * itself at work, else 空闲. Will come from the hub (redesign 11.2).
 */
export function keeperState(snapshot: HubSnapshot, keeper: SessionView): { tone: "waiting" | "working" | "idle"; text: string } {
  const working = leadersOf(snapshot, keeper.id).filter((l) => l.attention === "working").length;
  const busy = working ? `${working} 个 Leader 在干` : "";
  if (keeper.attention === "waiting") return { tone: "waiting", text: [ATTENTION_WORD.waiting, busy].filter(Boolean).join(" · ") };
  if (busy) return { tone: "working", text: busy };
  if (keeper.attention === "working") return { tone: "working", text: ATTENTION_WORD.working };
  return { tone: "idle", text: "空闲" };
}

/** A session's latest words: the first line of its last text, without Markdown marks. */
export function lastWords(snapshot: HubSnapshot, sessionId: string): string {
  const turns = snapshot.details[sessionId]?.turns ?? [];
  for (let i = turns.length - 1; i >= 0; i--) {
    const text = turns[i]?.blocks.findLast((b) => b.kind === "text");
    if (text?.kind === "text" && text.text.trim()) {
      return (text.text.trim().split("\n", 1)[0] ?? "").replace(/[*`#>_]/gu, "").trim();
    }
  }
  return "";
}
