// Grouping and ordering the screens share. In the real client the hub
// computes most of this (docs/redesign.md section 11.2); these stand in for
// it on fixtures and stay pure so they can be tested.

import { homeSessions } from "./boards";
import { runtimeForScope, machineScopeKey, scopeForLocation, type MachineScope } from "./machine";
import { NAMES } from "./names";
import { hasUserTrouble, isLiveOrUserTroubled } from "./trouble";
import { ATTENTION_RANK, ATTENTION_WORD } from "./words";
import type { EnvView, HubSnapshot, ProjectView, SessionView, TaskView } from "./types";

export function byAttention(a: SessionView, b: SessionView): number {
  return ATTENTION_RANK[a.attention] - ATTENTION_RANK[b.attention] || b.updatedAt - a.updatedAt;
}

/** On the lists: not ended, not archived, not hidden (pane unverified), not a worker its Leader looks after, not the Fire Keeper. */
export function isListed(s: SessionView): boolean {
  return !s.ended && !s.paneUnverified && s.attention !== "archived" && s.role !== "worker" && s.role !== "super";
}

/** Non-archived sessions on `machine` whose herdr pane cannot be verified (hidden from all lists). */
export function hiddenSessionsOnMachine(
  snapshot: HubSnapshot,
  machine: { id: string; name: string } | undefined,
): SessionView[] {
  if (!machine) return [];
  return snapshot.sessions
    .filter((s) => {
      if (!s.paneUnverified || s.attention === "archived") return false;
      if (s.machineId) return s.machineId === machine.id;
      if (s.id.startsWith(`${machine.id}/`)) return true;
      return s.machine === machine.name;
    })
    .sort((a, b) => a.startedAt - b.startedAt || a.id.localeCompare(b.id));
}

export function sessionById(snapshot: HubSnapshot, id: string | undefined): SessionView | undefined {
  return id ? snapshot.sessions.find((s) => s.id === id) : undefined;
}

export function projectById(snapshot: HubSnapshot, id: string | undefined): ProjectView | undefined {
  return id ? snapshot.projects.find((p) => p.id === id) : undefined;
}

/**
 * The project key a session belongs to: when the hub supports `ledger`,
 * strictly its canonical `projectId` (empty stays in 独行, docs/layout.md 12.7);
 * on legacy hubs without `ledger`, falls back to the derived `project` name.
 */
export function sessionProjectKey(snapshot: HubSnapshot, s: SessionView): string | undefined {
  if (snapshot.hub.caps.ledger) return s.projectId || undefined;
  return s.project || undefined;
}

export function taskById(snapshot: HubSnapshot, id: string | undefined): TaskView | undefined {
  return id ? snapshot.tasks.find((t) => t.id === id) : undefined;
}

/** The canonical task owned by a Leader session (matched by leaderSessionIds, leaderSessionId, or taskId fallback). */
export function taskOfSession(snapshot: HubSnapshot, session: SessionView | undefined): TaskView | undefined {
  if (!session) return undefined;
  return (
    snapshot.tasks.find((t) => t.leaderSessionId === session.id || Boolean(t.leaderSessionIds?.includes(session.id))) ??
    taskById(snapshot, session.taskId)
  );
}

export function projectKeepers(snapshot: HubSnapshot, projectId: string): SessionView[] {
  return snapshot.sessions.filter((s) => sessionProjectKey(snapshot, s) === projectId && s.role === "keeper" && isLiveOrUserTroubled(snapshot, s));
}

/** The project's own registered location, optionally the selected machine group's copy. */
export function projectLocation(snapshot: HubSnapshot, projectId: string, machineKey?: string) {
  const locations = projectById(snapshot, projectId)?.locations ?? [];
  if (!machineKey) return locations[0];
  const key = machineKey.startsWith("machine:") ? machineKey.slice("machine:".length) : machineKey;
  return locations.find((location) => machineScopeKey(location.machineId, location.envId) === key);
}

/**
 * The computer a new Keeper of the project starts on. Use the project's own
 * location, never the latest session's environment (R1/R2).
 */
export function smithMachine(snapshot: HubSnapshot, projectId: string, machineKey?: string): string | undefined {
  const location = projectLocation(snapshot, projectId, machineKey);
  if (location) return location.machineName || location.machineId;
  return projectKeepers(snapshot, projectId)[0]?.machine || undefined;
}

/** The filesystem where a new Keeper for this project will start, when it can be known. */
export function projectTargetScope(snapshot: HubSnapshot, projectId: string, machineKey?: string): MachineScope | undefined {
  const location = projectLocation(snapshot, projectId, machineKey);
  if (location) return scopeForLocation(location);
  if (!machineKey) return undefined;
  const key = machineKey.startsWith("machine:") ? machineKey.slice("machine:".length) : machineKey;
  const slash = key.indexOf("/");
  if (slash <= 0) return undefined;
  const machineId = key.slice(0, slash);
  return {
    key,
    machineId,
    machineName: snapshot.machines.find((machine) => machine.id === machineId)?.name ?? machineId,
  };
}

export function projectRuntime(snapshot: HubSnapshot, projectId: string, machineKey?: string) {
  const scope = projectTargetScope(snapshot, projectId, machineKey);
  return scope ? runtimeForScope(snapshot.envs, scope) : undefined;
}

/** Why a new Keeper cannot be started at the project's own location. */
export function projectRuntimeIssue(
  snapshot: HubSnapshot,
  projectId: string,
  machineKey?: string,
): "missing" | "offline" | undefined {
  const scope = projectTargetScope(snapshot, projectId, machineKey);
  if (!scope) return undefined;
  const runtime = runtimeForScope(snapshot.envs, scope);
  if (!runtime) return "missing";
  if (!runtime.online) return "offline";
  return undefined;
}

export function workersOf(snapshot: HubSnapshot, leaderId: string): SessionView[] {
  return snapshot.sessions.filter((s) => s.parentId === leaderId && s.role === "worker" && !s.paneUnverified).sort(byAttention);
}

/** A session's name on lists: its custom title, brief goal, or agent title (docs/layout.md 11.1). */
export function sessionName(s: SessionView): string {
  if (s.role === "super") return NAMES.superAgent;
  if (s.role === "keeper") return s.project ? NAMES.keeper(s.project) : s.titleByUser ? s.title : s.brief?.goal || s.title || NAMES.keeper("");
  return s.titleByUser ? s.title : s.brief?.goal || s.title;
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

const started = (s: SessionView) => s.turnStartedAt ?? s.startedAt;
const since = (a: SessionView, b: SessionView) => (a.trouble?.sinceMs ?? a.escalation?.at ?? a.updatedAt) - (b.trouble?.sinceMs ?? b.escalation?.at ?? b.updatedAt);

/**
 * The home page from top to bottom. Workers never appear: what they need
 * from the user comes up through their Leader. A waiting Leader is listed
 * once, among those that ask, not again in its project's group (ui-guidelines 0.4).
 */
export function keeperHome(snapshot: HubSnapshot): KeeperHome {
  const sessions = homeSessions(snapshot).filter((s) => isLiveOrUserTroubled(snapshot, s));
  // By project, the pinned first, then by computer: never by state, so a row stays put (ui-guidelines 7.10).
  const pinned = new Set(snapshot.projects.filter((p) => p.pinned).map((p) => p.id));
  const isPinned = (s: SessionView) => {
    const key = sessionProjectKey(snapshot, s);
    return key ? pinned.has(key) : false;
  };
  const keepers = sessions
    .filter((s) => s.role === "keeper")
    .sort((a, b) => Number(isPinned(b)) - Number(isPinned(a)) || a.project.localeCompare(b.project) || a.machine.localeCompare(b.machine));
  const leaders = sessions.filter((s) => s.role === "leader");
  const solo = sessions.filter((s) => s.role === "solo");
  const isWaiting = (s: SessionView) => s.attention === "waiting" || hasUserTrouble(snapshot, s);
  // The team's questions first, then solo sessions; the longest waiting first.
  const waiting = [
    ...[...keepers, ...leaders].filter(isWaiting).sort(since),
    ...solo.filter(isWaiting).sort(since),
  ];
  const groups = new Map<string, SessionView[]>();
  for (const leader of leaders.filter((s) => !isWaiting(s))) {
    const groupKey = sessionProjectKey(snapshot, leader) ?? leader.project;
    groups.set(groupKey, [...(groups.get(groupKey) ?? []), leader]);
  }
  return {
    superAgent: snapshot.sessions.find((s) => s.role === "super" && isLiveOrUserTroubled(snapshot, s)),
    waiting,
    keepers,
    leaderGroups: [...groups]
      .map(([project, list]) => ({ project, leaders: list.sort((a, b) => byAttention(a, b) || started(a) - started(b)) }))
      .sort((a, b) => a.project.localeCompare(b.project)),
    solo: solo.filter((s) => !isWaiting(s)).sort(byAttention),
  };
}

/** A Keeper's Leaders that are not done, waiting first. */
export function leadersOf(snapshot: HubSnapshot, keeperId: string): SessionView[] {
  return snapshot.sessions.filter((s) => s.parentId === keeperId && s.role === "leader" && isLiveOrUserTroubled(snapshot, s)).sort(byAttention);
}

/** Where a Keeper runs, when its project has more than one: the words that tell them apart (ui-guidelines 7.7). */
export function keeperWhere(snapshot: HubSnapshot, keeper: SessionView): string | undefined {
  const key = sessionProjectKey(snapshot, keeper);
  const same = snapshot.sessions.filter((s) => s.role === "keeper" && sessionProjectKey(snapshot, s) === key && isLiveOrUserTroubled(snapshot, s));
  return same.length > 1 ? keeper.machine : undefined;
}

/**
 * A Keeper's state in one sentence, the most pressing first (docs/layout.md
 * 11.2): 要你回答 (with how many Leaders work), then Leaders at work, then
 * itself at work, else 空闲. Will come from the hub (redesign 11.2).
 */
export function keeperState(snapshot: HubSnapshot, keeper: SessionView): { tone: "waiting" | "working" | "idle"; text: string } {
  const working = leadersOf(snapshot, keeper.id).filter((l) => l.attention === "working").length;
  const busy = working ? `${working} 个 Leader 工作中` : "";
  if (keeper.attention === "waiting" || hasUserTrouble(snapshot, keeper)) return { tone: "waiting", text: [ATTENTION_WORD.waiting, busy].filter(Boolean).join(" · ") };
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

/** Whether a session currently has non-whitespace unsynced or synced draft text (cleared tombstones carry empty text). */
export function hasSessionDraft(session: Pick<SessionView, "draft"> | undefined): boolean {
  return Boolean(session?.draft?.text.trim());
}

/** Environments where 「新建会话」 can launch: headless runtimes only (R2/R3). */
export function isLaunchEnv(env: EnvView): boolean {
  return env.launchable && env.hostKind === "runtime";
}

/** Show the machine picker whenever the fleet knows a machine, so a missing runtime can be explained instead of silently hiding the action. */
export function canOpenNewSession(hub: Pick<HubSnapshot, "hub" | "envs">): boolean {
  return hub.hub.role === "owner" && hub.hub.connected && hub.envs.length > 0;
}

/** Finds the environment owning a `machine/env/session` key, if known in the snapshot. */
export function sessionEnv(snapshot: HubSnapshot, sessionId: string): EnvView | undefined {
  const first = sessionId.indexOf("/");
  if (first <= 0) return undefined;
  const second = sessionId.indexOf("/", first + 1);
  if (second <= first + 1) return undefined;
  const machineId = sessionId.slice(0, first);
  const envId = sessionId.slice(first + 1, second);
  return snapshot.envs.find((env) => env.machineId === machineId && env.envId === envId);
}
