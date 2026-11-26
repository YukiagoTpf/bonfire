// Grouping and ordering the screens share. In the real client the hub
// computes most of this (docs/redesign.md section 11.2); these stand in for
// it on fixtures and stay pure so they can be tested.

import { ATTENTION_RANK, AGENT_NAME, ATTENTION_WORD, SUPERAGENT_NAME } from "./words";
import type { HubSnapshot, SessionView, TaskView } from "./types";

export function byAttention(a: SessionView, b: SessionView): number {
  return ATTENTION_RANK[a.attention] - ATTENTION_RANK[b.attention] || b.updatedAt - a.updatedAt;
}

/** On the home lists: not ended, not archived, not a worker its Leader looks after, not the SuperAgent. */
export function isListed(s: SessionView): boolean {
  return !s.ended && s.attention !== "archived" && s.role !== "worker" && s.role !== "super";
}

export interface NowGroups {
  waiting: SessionView[];
  fresh: SessionView[];
  working: SessionView[];
  keepers: SessionView[];
  quiet: SessionView[];
}

/** 「现在」: what needs you, what moved, what runs (docs/layout.md 11.2). */
export function nowGroups(snapshot: HubSnapshot): NowGroups {
  const listed = snapshot.sessions.filter(isListed).sort(byAttention);
  return {
    waiting: listed.filter((s) => s.attention === "waiting"),
    fresh: listed.filter((s) => s.attention === "new"),
    working: listed.filter((s) => s.attention === "working"),
    keepers: listed.filter((s) => s.role === "keeper"),
    quiet: listed.filter((s) => s.attention === "quiet"),
  };
}

/**
 * 「2 个 Keeper · 3 个 Leader 在跑 · 4 件等你」 (ui-guidelines 11.8).
 * `waiting`: the number the page's 等你 list shows, when it holds rows
 * for a moment (an answered card, a list held still), so the two agree.
 */
export function nowSummary(snapshot: HubSnapshot, shown: { waiting?: number } = {}): string {
  const listed = snapshot.sessions.filter(isListed);
  const keepers = listed.filter((s) => s.role === "keeper").length;
  const leaders = listed.filter((s) => s.role === "leader").length;
  const waiting = shown.waiting ?? listed.filter((s) => s.attention === "waiting").length;
  const working = listed.filter((s) => s.attention === "working").length;
  const parts: string[] = [];
  if (keepers || leaders) {
    if (keepers) parts.push(`${keepers} 个 Keeper`);
    if (leaders) parts.push(`${leaders} 个 Leader 在跑`);
  } else if (working) {
    parts.push(`${working} 个工作中`);
  }
  if (waiting) parts.push(`${waiting} 件等你`);
  return parts.join(" · ");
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

export function projectTasks(snapshot: HubSnapshot, project: string): TaskView[] {
  return snapshot.tasks
    .filter((t) => t.projectId === project)
    .sort((a, b) => Number(a.state === "done") - Number(b.state === "done") || b.updatedAt - a.updatedAt);
}

/** 独行: sessions with no team role. */
export function projectSolo(snapshot: HubSnapshot, project: string): SessionView[] {
  return snapshot.sessions.filter((s) => s.project === project && s.role === "solo").sort(byAttention);
}

export function workersOf(snapshot: HubSnapshot, leaderId: string): SessionView[] {
  return snapshot.sessions.filter((s) => s.parentId === leaderId && s.role === "worker").sort(byAttention);
}

/** Counts per state for a project row (Workers left to their Leader, layout 11.7). */
export function projectCounts(snapshot: HubSnapshot, project: string) {
  const listed = snapshot.sessions.filter((s) => s.project === project && isListed(s));
  return {
    waiting: listed.filter((s) => s.attention === "waiting").length,
    working: listed.filter((s) => s.attention === "working").length,
    fresh: listed.filter((s) => s.attention === "new").length,
    total: snapshot.sessions.filter((s) => s.project === project && !s.ended).length,
  };
}

/**
 * The second line of a session row (ui-guidelines 7.1): project · agent ·
 * computer · what it does; 「等你」 first when waiting. Leave out what the
 * group title already says (0.4).
 */
export function sessionSubtitle(s: SessionView, omit: { project?: boolean } = {}, doing?: string): string {
  const parts: string[] = [];
  if (s.attention === "waiting") parts.push(s.brief?.ask ? `等你：${s.brief.ask}` : ATTENTION_WORD.waiting);
  if (!omit.project) parts.push(s.project);
  parts.push(AGENT_NAME[s.agent], s.machine);
  // Working: what it does right now, as the session page's last line says it (ui-guidelines 9.7).
  const now = s.attention === "working" ? (doing ?? s.brief?.now) : s.attention !== "waiting" ? s.brief?.now : undefined;
  if (now) parts.push(now);
  return parts.join(" · ");
}

/** A session's name on lists: the brief's goal, else its title (docs/layout.md 11.1). */
export function sessionName(s: SessionView): string {
  if (s.role === "super") return SUPERAGENT_NAME;
  if (s.role === "keeper") return `${s.project} Keeper`;
  return s.brief?.goal || s.title;
}

// --- The Keeper-first home (layout D, docs/layout.md 11.2) -------------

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
 * once, under 等你, not again in its project's group (ui-guidelines 0.4).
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

/**
 * 「acme-api Keeper」, with where it runs when the project has more than
 * one (「· my-mac」, docs/layout.md 11.2).
 */
export function keeperName(snapshot: HubSnapshot, keeper: SessionView): string {
  const where = keeperWhere(snapshot, keeper);
  return where ? `${keeper.project} Keeper · ${where}` : `${keeper.project} Keeper`;
}

/** Where a Keeper runs, when its project has more than one: the words that tell them apart (ui-guidelines 7.7). */
export function keeperWhere(snapshot: HubSnapshot, keeper: SessionView): string | undefined {
  const same = snapshot.sessions.filter((s) => s.role === "keeper" && s.project === keeper.project && live(s));
  return same.length > 1 ? keeper.machine : undefined;
}

/**
 * A Keeper's state in one sentence, the most pressing first (docs/layout.md
 * 11.2): 等你 (with how many Leaders work), then Leaders at work, then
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
