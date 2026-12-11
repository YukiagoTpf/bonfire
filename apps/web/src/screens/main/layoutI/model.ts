import { homeSessions } from "@/model/boards";
import { machineScopeKey, scopeForLocation, scopeForSession, wslDistro, type MachineScope } from "@/model/machine";
import { sessionProjectKey, workersOf } from "@/model/selectors";
import { runsOnMachine } from "@/model/localMachine";
import { hasUserTrouble, isLiveOrUserTroubled } from "@/model/trouble";
import type { HubSnapshot, InteractionView, ProjectView, SessionView as Session } from "@/model/types";
import { hasWorktreeAsk } from "@/model/worktree";

/** Synthetic sidebar workspace key for ungrouped solo sessions on a `ledger` hub (docs/layout.md §12.7). */
export const SOLO_REPO_KEY = "__solo__";

/**
 * Where a session or a repo stands in layout I's desktop (docs/layout.md
 * section 12), the most pressing first: something to answer (a red dot),
 * an error (the danger triangle), at work (a still amber dot), done and
 * not seen yet (an ink dot, the name in bold), idle (nothing), ended (a
 * check, tabs only).
 */
export type IState = "asks" | "error" | "working" | "unseen" | "idle" | "ended";

const RANK: Record<IState, number> = { asks: 0, error: 1, working: 2, unseen: 3, idle: 4, ended: 5 };

export function mostPressing(states: Iterable<IState>): IState {
  let best: IState = "idle";
  for (const s of states) if (s !== "ended" && RANK[s] < RANK[best]) best = s;
  return best;
}

/** A repo: a canonical Project (when hub has `ledger`), the bottom 「独行」 bucket, or a legacy project@computer workspace. */
export interface Repo {
  /**
   * Unique among the repos and steady while it is open: canonical `Project.id`
   * (or `SOLO_REPO_KEY`) when hub has `ledger`; legacy `project@computer`.
   */
  key: string;
  /** Base match key across minor moves. */
  base: string;
  /** Canonical Project.id when hub has `ledger` and this is not the 「独行」 bucket. */
  projectId?: string;
  /** True for the bottom 「独行」 workspace on a `ledger` hub. */
  isSolo?: boolean;
  project: string;
  machine: string;
  /** Machine id and filesystem scope for machine-first grouping. */
  machineId?: string;
  machineKey?: string;
  wsl?: string;
  /** Tells it from another repo of the project on the same computer (ui-guidelines 7.7), or from same-named projects in the same machine group. */
  where?: string;
  /** Primary directory path (first project location), used for disambiguation. */
  dir?: string;
  /** Primary Keeper (first live Keeper in this workspace). */
  smith?: Session;
  /** All live Smiths in this workspace (multiple when a canonical project runs Smiths on more than one computer). */
  smiths?: Session[];
  /** With no live Keeper: the one that ran last, ended, so its conversation still opens in the Keeper tab (and resumes). */
  lastSmith?: Session;
  /** Its Leaders in the order they started, the ended ones too (their tabs show a check). */
  leaders: Session[];
  solo: Session[];
}

export type PendingInteraction = InteractionView & { state: "pending" };

/** A session's cards still waiting on the user, in order. */
export function pendingOf(hub: HubSnapshot, sessionId: string): PendingInteraction[] {
  const out: PendingInteraction[] = [];
  for (const turn of hub.details[sessionId]?.turns ?? []) {
    for (const block of turn.blocks) {
      if (block.kind === "interaction" && block.interaction.state === "pending") out.push(block.interaction as PendingInteraction);
    }
  }
  return out;
}

/** A Worker's card waiting on the user, which comes up to its Leader (Workers never ask anyone else). */
export interface WorkerAsk {
  worker: Session;
  interaction: PendingInteraction;
  /** Since when it waits: the start of the turn that holds the card, fixed while the card is open (cards carry no time of their own). */
  since: number;
}

export function workerAsks(hub: HubSnapshot, leader: Session): WorkerAsk[] {
  if (leader.role !== "leader") return [];
  return workersOf(hub, leader.id)
    .filter((w) => !w.ended)
    .flatMap((worker) =>
      (hub.details[worker.id]?.turns ?? []).flatMap((turn) =>
        turn.blocks.flatMap((block) =>
          block.kind === "interaction" && block.interaction.state === "pending" ? [{ worker, interaction: block.interaction as PendingInteraction, since: turn.startedAt }] : [],
        ),
      ),
    );
}

function lastTurnFailed(hub: HubSnapshot, s: Session): boolean {
  const last = hub.details[s.id]?.turns.at(-1);
  return Boolean(last?.blocks.some((b) => b.kind === "notice" && b.tone === "error"));
}

/** True when a visible Worker has no visible Leader (matching home.ts leaderOf fallback). */
export function isDetachedWorker(hub: HubSnapshot, s: Session): boolean {
  if (s.role !== "worker" || s.paneUnverified) return false;
  const parent = s.parentId ? hub.sessions.find((x) => x.id === s.parentId) : undefined;
  return !parent || Boolean(parent.paneUnverified) || parent.role !== "leader";
}

/** Waiting on the user: its own question, user-facing trouble, worktree ASK, or for a Leader one of its Workers'. */
export function asks(hub: HubSnapshot, s: Session): boolean {
  if (s.paneUnverified) return false;
  if (hasUserTrouble(hub, s) || hasWorktreeAsk(hub, s)) return true;
  if (s.ended || s.role === "super") return false;
  if (s.attention === "waiting") return true;
  if (s.role === "worker") return isDetachedWorker(hub, s) && pendingOf(hub, s.id).length > 0;
  return s.role === "leader" && workerAsks(hub, s).length > 0;
}

/**
 * The rule for who asks, shared by layouts H and I: the session to answer
 * for `s`, as the waiting card reads it. `s` when it asks itself, has
 * actionable trouble, or asks about its ended worktree; for a Leader that does
 * not but whose Worker does, the Leader with that Worker's card as its
 * escalation, so the answer goes to the card where it lives (model/cards
 * answer()) and the red dot is on the Leader's row (Workers have no rows of
 * their own). When a Worker's Leader is hidden (`paneUnverified`), falls back
 * to the visible Worker itself, matching `buildHomeModel`.
 */
export function askTarget(hub: HubSnapshot, s: Session): { session: Session; worker?: Session } | undefined {
  if (s.paneUnverified) return undefined;
  if (hasUserTrouble(hub, s) || hasWorktreeAsk(hub, s)) return { session: s };
  if (s.ended || s.role === "super") return undefined;
  if (s.role === "worker") {
    if (!isDetachedWorker(hub, s)) return undefined;
    const firstCard = pendingOf(hub, s.id)[0];
    if (firstCard) {
      const turn = (hub.details[s.id]?.turns ?? []).find((t) =>
        t.blocks.some((b) => b.kind === "interaction" && b.interaction.id === firstCard.id),
      );
      const since = turn?.startedAt ?? s.escalation?.at ?? s.updatedAt;
      const text =
        firstCard.kind === "permission"
          ? (s.brief?.ask ?? "要你允许")
          : firstCard.kind === "form"
            ? (s.brief?.ask ?? (firstCard.title || "要你填写"))
            : (s.brief?.ask ?? s.brief?.now ?? "要你回答");
      return {
        session: { ...s, attention: "waiting", escalation: { text, card: { sessionId: s.id, interactionId: firstCard.id }, at: since } },
        worker: s,
      };
    }
    if (s.attention === "waiting") return { session: s, worker: s };
    return undefined;
  }
  if (s.attention === "waiting") {
    const from = s.escalation?.card ? hub.sessions.find((x) => x.id === s.escalation?.card?.sessionId && x.role === "worker") : undefined;
    return { session: s, worker: from };
  }
  const first = workerAsks(hub, s)[0];
  if (!first) return undefined;
  const { worker, interaction, since } = first;
  const text =
    interaction.kind === "permission"
      ? (worker.brief?.ask ?? "要你允许")
      : interaction.kind === "form"
        ? (worker.brief?.ask ?? (interaction.title || "要你填写"))
        : (worker.brief?.ask ?? worker.brief?.now ?? "要你回答");
  return {
    session: { ...s, attention: "waiting", escalation: { text, card: { sessionId: worker.id, interactionId: interaction.id }, at: since } },
    worker,
  };
}

/** A session's state; `own`: its own only, without a Worker's question rolled up (a Leader's header says what the Leader itself does). */
export function sessionState(hub: HubSnapshot, s: Session, own = false): IState {
  if (own ? (hasUserTrouble(hub, s) || hasWorktreeAsk(hub, s) || (!s.ended && s.attention === "waiting")) : asks(hub, s)) return "asks";
  if (s.ended) return "ended";
  if ((s.workers?.failed ?? 0) > 0 || lastTurnFailed(hub, s)) return "error";
  if (s.attention === "working") return "working";
  if (s.attention === "new") return "unseen";
  return "idle";
}

const repoSmiths = (repo: Repo): Session[] => (repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : []);

function detachedProjectWorkers(hub: HubSnapshot, repo: Repo): Session[] {
  return homeSessions(hub).filter((s) => {
    if (!isDetachedWorker(hub, s) || s.ended) return false;
    const parent = s.parentId ? hub.sessions.find((x) => x.id === s.parentId) : undefined;
    const projectKey = sessionProjectKey(hub, s) || (parent ? sessionProjectKey(hub, parent) : "");
    if (repo.projectId) return projectKey === repo.projectId;
    return Boolean(repo.project && (s.project === repo.project || parent?.project === repo.project));
  });
}

/** Everything in the repo rolled up: its Keeper(s), its Leaders and their Workers, its solo sessions: the most pressing state of them all (docs/layout.md 12.5). Unreviewed notes/evidence never raise a red dot (4.3). */
export function repoState(hub: HubSnapshot, repo: Repo): IState {
  const all = [...repoSmiths(repo), ...repo.leaders.filter((l) => isLiveOrUserTroubled(hub, l)), ...repo.solo.filter((s) => isLiveOrUserTroubled(hub, s))];
  const workers = [...repo.leaders.filter((l) => !l.ended).flatMap((l) => workersOf(hub, l.id)), ...detachedProjectWorkers(hub, repo)];
  return mostPressing([...all, ...workers].map((s) => sessionState(hub, s)));
}

/** State inside a project's tree branch (Smiths, live/troubled Leaders, and their Workers; solo sessions live in 「独行」). */
export function projectTreeState(hub: HubSnapshot, repo: Repo): IState {
  const all = [...repoSmiths(repo), ...repo.leaders.filter((l) => isLiveOrUserTroubled(hub, l))];
  const workers = [...repo.leaders.filter((l) => !l.ended).flatMap((l) => workersOf(hub, l.id)), ...detachedProjectWorkers(hub, repo)];
  return mostPressing([...all, ...workers].map((s) => sessionState(hub, s)));
}

/** Things inside a project's tree branch waiting on the user. */
export function projectTreeAskCount(hub: HubSnapshot, repo: Repo): number {
  const own = [...repoSmiths(repo), ...repo.leaders].filter(
    (s) => (isLiveOrUserTroubled(hub, s) && (hasUserTrouble(hub, s) || s.attention === "waiting")) || hasWorktreeAsk(hub, s),
  ).length;
  const fromWorkers = repo.leaders
    .filter((l) => !l.ended && !hasUserTrouble(hub, l) && l.attention !== "waiting")
    .reduce((n, l) => n + workerAsks(hub, l).length, 0);
  const workerTrouble = repo.leaders
    .filter((l) => !l.ended)
    .flatMap((l) => workersOf(hub, l.id))
    .filter((w) => hasUserTrouble(hub, w)).length;
  const detached = detachedProjectWorkers(hub, repo).filter((w) => asks(hub, w)).length;
  return own + fromWorkers + workerTrouble + detached;
}

/** A computer's 「独行」 row rolled up while folded (docs/layout.md 12.1): the most pressing state of its sessions and how many wait on the user. */
export function soloBranchState(hub: HubSnapshot, sessions: readonly Session[]): { state: IState; asks: number; working: number } {
  const states = sessions.map((s) => sessionState(hub, s));
  return {
    state: mostPressing(states),
    asks: states.filter((st) => st === "asks").length,
    working: states.filter((st) => st === "working").length,
  };
}

/** The expansion key of a computer's 「独行」 row, stored beside the computer groups' own (per space). */
export const soloBranchKey = (groupKey: string): string => `solo:${groupKey}`;

/** Things in the repo to answer, for the screen reader's 「有 2 件要你回答」. */
export function repoAskCount(hub: HubSnapshot, repo: Repo): number {
  const own = [...repoSmiths(repo), ...repo.leaders, ...repo.solo].filter(
    (s) => (isLiveOrUserTroubled(hub, s) && (hasUserTrouble(hub, s) || s.attention === "waiting")) || hasWorktreeAsk(hub, s),
  ).length;
  // A Worker's card that its Leader does not pass up itself still counts once.
  const fromWorkers = repo.leaders
    .filter((l) => !l.ended && !hasUserTrouble(hub, l) && l.attention !== "waiting")
    .reduce((n, l) => n + workerAsks(hub, l).length, 0);
  const workerTrouble = repo.leaders
    .filter((l) => !l.ended)
    .flatMap((l) => workersOf(hub, l.id))
    .filter((w) => hasUserTrouble(hub, w)).length;
  const detached = detachedProjectWorkers(hub, repo).filter((w) => asks(hub, w)).length;
  return own + fromWorkers + workerTrouble + detached;
}

const byStart = (a: Session, b: Session) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);

/**
 * The repos, as the sidebar lists them:
 * - On an L1+ hub (`hub.hub.caps.ledger`): one row per canonical `Project`
 *   (multi-machine locations merged into one row, pinned first then by name),
 *   plus a bottom 「独行」 workspace for sessions with empty `projectId`
 *   (docs/layout.md §12.7).
 * - On a legacy hub: one repo per project × computer as in §12.5.
 */
export function reposOf(hub: HubSnapshot, machineId?: string): Repo[] {
  const order = machineId ? (a: Session, b: Session) =>
    Number(runsOnMachine(b.id, machineId)) - Number(runsOnMachine(a.id, machineId)) || byStart(a, b) : byStart;
  const sessions = homeSessions(hub).filter((s) => s.attention !== "archived" && s.role !== "super" && s.role !== "worker");
  if (hub.hub.caps.ledger) {
    const out: Repo[] = [];
    const knownIds = new Set(hub.projects.map((p) => p.id));
    for (const p of hub.projects) {
      const mine = sessions.filter((s) => sessionProjectKey(hub, s) === p.id);
      const smiths = mine.filter((s) => s.role === "keeper" && isLiveOrUserTroubled(hub, s)).sort(order);
      const leaders = mine.filter((s) => s.role === "leader").sort(order);
      const solo = mine.filter((s) => s.role === "solo").sort(order);
      const machines = [...new Set([...p.machines, ...mine.map((s) => s.machine).filter(Boolean)])];
      out.push({
        key: p.id,
        base: p.id,
        projectId: p.id,
        project: p.name,
        machine: machines.join(" · "),
        dir: p.locations[0]?.dir,
        smith: smiths[0],
        smiths,
        lastSmith: smiths.length === 0 ? lastEnded(mine) : undefined,
        leaders,
        solo,
      });
    }
    assignDuplicateProjectWhere(out);
    const ungrouped = sessions.filter((s) => {
      const pid = sessionProjectKey(hub, s);
      return !pid || !knownIds.has(pid);
    });
    if (ungrouped.length > 0) {
      out.push({
        key: SOLO_REPO_KEY,
        base: SOLO_REPO_KEY,
        isSolo: true,
        project: "独行",
        machine: "",
        smiths: [],
        leaders: ungrouped.filter((s) => s.role === "leader").sort(order),
        solo: ungrouped.filter((s) => s.role !== "leader").sort(order),
      });
    }
    return out;
  }

  const projects = [...new Set([...hub.projects.map((p) => p.id), ...sessions.map((s) => s.project).filter(Boolean)])];
  const out: Repo[] = [];
  for (const project of projects) {
    const mine = sessions.filter((s) => s.project === project);
    const smiths = mine.filter((s) => s.role === "keeper" && isLiveOrUserTroubled(hub, s)).sort(byStart);
    const leaders = mine.filter((s) => s.role === "leader").sort(order);
    const solo = mine.filter((s) => s.role === "solo").sort(order);
    if (smiths.length === 0) {
      const lastSmith = lastEnded(mine);
      const machine = lastSmith?.machine ?? mine[0]?.machine ?? hub.projects.find((p) => p.id === project)?.machines[0] ?? "";
      const base = `${project}@${machine}`;
      out.push({ key: base, base, project, machine, smiths: [], lastSmith, leaders, solo });
      continue;
    }
    const smithIds = new Set(smiths.map((k) => k.id));
    for (const [i, smith] of smiths.entries()) {
      const first = i === 0;
      const owns = (s: Session) => (s.parentId && smithIds.has(s.parentId) ? s.parentId === smith.id : s.machine === smith.machine || (first && !smiths.some((k) => k.machine === s.machine)));
      const base = `${project}@${smith.machine}`;
      const twins = smiths.filter((k) => k.machine === smith.machine);
      const nth = twins.indexOf(smith);
      out.push({
        key: nth === 0 ? base : `${base}@${smith.cwd ?? smith.id}`,
        base,
        where: twins.length > 1 ? dirTail(smith.cwd) ?? `#${nth + 1}` : undefined,
        project,
        machine: smith.machine,
        smith,
        smiths: [smith],
        leaders: leaders.filter(owns),
        solo: solo.filter((s) => s.machine === smith.machine || (first && !smiths.some((k) => k.machine === s.machine))),
      });
    }
  }
  return out;
}

/** The Keeper that started last among `sessions`, all ended (callers ask only when none runs). */
function lastEnded(sessions: Session[]): Session | undefined {
  return sessions.filter((s) => s.role === "keeper").sort(byStart).at(-1);
}

/** Adds a folder qualifier only when same-named projects share one machine group. */
function assignDuplicateProjectWhere(repos: Repo[]) {
  const byNameAndMachine = new Map<string, Repo[]>();
  for (const repo of repos) {
    if (repo.isSolo) continue;
    const key = `${repo.project}\0${repo.machineKey ?? repo.machine}`;
    const group = byNameAndMachine.get(key);
    if (group) group.push(repo);
    else byNameAndMachine.set(key, [repo]);
  }
  for (const group of byNameAndMachine.values()) {
    if (group.length <= 1) continue;
    for (const repo of group) {
      repo.where = shortDisambiguatingFolder(repo.dir);
    }
  }
}

function shortDisambiguatingFolder(dir: string | undefined): string | undefined {
  if (!dir) return undefined;
  const parts = dir.replace(/[\\/]+$/u, "").split(/[\\/]/u).filter(Boolean);
  if (parts.length <= 2) return dir;
  return parts.slice(-2).join("/");
}

/** A directory's last part: "/home/me/acme-api-2" → "acme-api-2". */
function dirTail(dir: string | undefined): string | undefined {
  return dir?.replace(/[\\/]+$/u, "").split(/[\\/]/u).at(-1) || undefined;
}

/**
 * The repo `key` names, also when its key moved (a second Keeper became
 * the first, the repo lost its last Keeper): one with the same
 * project@computer, the one holding `sessions` (the open tabs) first.
 */
export function findRepo(repos: Repo[], key: string | undefined, sessions: readonly string[] = []): Repo | undefined {
  if (!key) return undefined;
  const exact = repos.find((r) => r.key === key);
  if (exact) return exact;
  const same = repos.filter((r) => key === r.base || key.startsWith(`${r.base}@`));
  const holds = (r: Repo) => sessions.some((id) => repoSmiths(r).some((k) => k.id === id) || r.lastSmith?.id === id || r.leaders.some((l) => l.id === id) || r.solo.some((x) => x.id === id));
  return same.find(holds) ?? same[0];
}

/** The repos by computer (legacy hubs without `ledger` capability). */
export function reposByMachine(hub: HubSnapshot, machineId?: string): Array<{ machine: string; online: boolean; repos: Repo[] }> {
  const repos = reposOf(hub, machineId);
  const names = [...new Set([...hub.machines.map((m) => m.name), ...repos.map((r) => r.machine)])];
  return names
    .map((machine) => ({
      machine,
      online: hub.machines.find((m) => m.name === machine)?.online ?? false,
      repos: repos.filter((r) => r.machine === machine).sort((a, b) => a.project.localeCompare(b.project)),
    }))
    .filter((g) => g.repos.length > 0);
}

/** The repo a session belongs to: a Worker through its Leader. */
export function repoOfSession(hub: HubSnapshot, repos: Repo[], id: string | undefined): Repo | undefined {
  const s = hub.sessions.find((x) => x.id === id);
  if (!s) return undefined;
  const target = s.role === "worker" ? (hub.sessions.find((x) => x.id === s.parentId) ?? s) : s;
  return repos.find(
    (r) => repoSmiths(r).some((k) => k.id === target.id) || r.lastSmith?.id === target.id || r.leaders.some((l) => l.id === target.id) || r.solo.some((x) => x.id === target.id),
  );
}

/** Live Leaders: the count beside a repo's name. */
export function runningLeaders(repo: Repo): number {
  return repo.leaders.filter((l) => !l.ended).length;
}

interface ProjectScope extends MachineScope {
  dir?: string;
}

function projectScopes(hub: HubSnapshot, project: ProjectView, sessions: Session[]): ProjectScope[] {
  const scopes = new Map<string, ProjectScope>();
  for (const location of project.locations) {
    const scope = scopeForLocation(location);
    if (!scopes.has(scope.key)) scopes.set(scope.key, { ...scope, dir: location.dir });
  }
  for (const session of sessions) {
    const scope = scopeForSession(hub, session);
    if (!scopes.has(scope.key)) scopes.set(scope.key, scope);
  }
  if (scopes.size === 0) {
    const machineName = project.machines[0] ?? "";
    const machine = hub.machines.find((m) => m.name === machineName || m.id === machineName);
    const machineId = machine?.id ?? machineName;
    scopes.set(`${machineId}/native`, {
      key: `${machineId}/native`,
      machineId,
      machineName: machineName || machineId,
      dir: project.locations[0]?.dir,
    });
  }
  return [...scopes.values()];
}

/**
 * Projects for the IA-1 sidebar tree. R4: one row per project within its
 * machine/filesystem scope; the machine headers are built separately. On
 * legacy hubs `reposOf` already splits project@computer, so there is no second
 * multi-machine merging path here.
 */
export function treeReposOf(hub: HubSnapshot, machineId?: string): Repo[] {
  const home = homeSessions(hub);
  if (!hub.hub.caps.ledger) {
    return reposOf({ ...hub, sessions: home }, machineId)
      .filter((r) => !r.isSolo)
      .map((r) => ({ ...r, solo: [], ...repoScope(hub, r) }));
  }

  const sessions = home.filter((s) => s.attention !== "archived" && s.role !== "super" && s.role !== "worker");
  const out: Repo[] = [];
  for (const project of hub.projects) {
    const mine = sessions.filter((s) => sessionProjectKey(hub, s) === project.id);
    const scopes = projectScopes(hub, project, mine);
    for (const [scopeIndex, scope] of scopes.entries()) {
      const inScope = scopes.length === 1 ? mine : mine.filter((s) => scopeForSession(hub, s).key === scope.key);
      const smiths = inScope.filter((s) => s.role === "keeper" && isLiveOrUserTroubled(hub, s)).sort(byStart);
      const leaders = inScope.filter((s) => s.role === "leader").sort(byStart);
      const key = scopes.length > 1 && scopeIndex > 0 ? `${project.id}@${scope.key}` : project.id;
      out.push({
        key,
        base: project.id,
        projectId: project.id,
        project: project.name,
        machine: scope.machineName,
        machineId: scope.machineId,
        machineKey: scope.key,
        ...(scope.wsl ? { wsl: scope.wsl } : {}),
        dir: scope.dir ?? project.locations[0]?.dir,
        smith: smiths[0],
        smiths,
        lastSmith: smiths.length === 0 ? lastEnded(inScope) : undefined,
        leaders,
        solo: [],
      });
    }
  }
  assignDuplicateProjectWhere(out);
  return out;
}

/** Resolves a legacy repo's display machine to a filesystem scope. */
function repoScope(hub: HubSnapshot, repo: Repo): Partial<Repo> {
  if (repo.machineKey) return {};
  const sample = repo.smith ?? repo.smiths?.[0] ?? repo.lastSmith ?? repo.leaders[0] ?? repo.solo[0];
  if (sample) {
    const scope = scopeForSession(hub, sample);
    return { machineId: scope.machineId, machineKey: scope.key, machine: scope.machineName, ...(scope.wsl ? { wsl: scope.wsl } : {}) };
  }
  const project = hub.projects.find((p) => p.id === repo.projectId || p.name === repo.project);
  const location = project?.locations.find((l) => l.machineName === repo.machine) ?? project?.locations[0];
  if (location) {
    const scope = scopeForLocation(location);
    return { machineId: scope.machineId, machineKey: scope.key, ...(scope.wsl ? { wsl: scope.wsl } : {}) };
  }
  const machine = hub.machines.find((m) => m.name === repo.machine || m.id === repo.machine);
  const machineId = machine?.id ?? repo.machine;
  return { machineId, machineKey: machineScopeKey(machineId, undefined) };
}

export interface MachineGroup {
  key: string;
  machineId: string;
  name: string;
  label: string;
  wsl?: string;
  online: boolean;
  local: boolean;
  repos: Repo[];
  solo: Session[];
  projectCount: number;
  waitingCount: number;
  runningCount: number;
  latestAt: number;
}

/** Machine → projects and that machine's solo sessions (R4). */
export function machineGroupsOf(
  hub: HubSnapshot,
  repos: readonly Repo[],
  solo: readonly Session[],
  localMachineId?: string,
): MachineGroup[] {
  const groups = new Map<string, MachineGroup>();
  // Distinct distros per machine: a distro's herdr env and its runtime count once.
  const distros = new Map<string, Set<string>>();
  for (const env of hub.envs) {
    const distro = wslDistro(env.envId);
    if (!distro) continue;
    const seen = distros.get(env.machineId) ?? new Set<string>();
    seen.add(distro);
    distros.set(env.machineId, seen);
  }
  const multipleWsl = new Map([...distros].map(([machineId, seen]) => [machineId, seen.size]));

  const ensure = (scope: MachineScope): MachineGroup => {
    const existing = groups.get(scope.key);
    if (existing) return existing;
    const machine = hub.machines.find((m) => m.id === scope.machineId || m.name === scope.machineName);
    const online = machine?.online ?? hub.envs.some((e) => e.machineId === scope.machineId && e.online);
    const wslCount = multipleWsl.get(scope.machineId) ?? 0;
    const label = scope.wsl && wslCount > 1
      ? `${scope.machineName} · WSL (${scope.wsl})`
      : scope.wsl ? `${scope.machineName} · WSL` : scope.machineName;
    const group: MachineGroup = {
      key: scope.key,
      machineId: scope.machineId,
      name: scope.machineName,
      label,
      ...(scope.wsl ? { wsl: scope.wsl } : {}),
      online,
      local: Boolean(localMachineId && !scope.wsl && scope.machineId === localMachineId),
      repos: [],
      solo: [],
      projectCount: 0,
      waitingCount: 0,
      runningCount: 0,
      latestAt: 0,
    };
    groups.set(scope.key, group);
    return group;
  };

  for (const repo of repos) {
    if (repo.isSolo) continue;
    const sample = repo.smith ?? repo.smiths?.[0] ?? repo.lastSmith ?? repo.leaders[0] ?? repo.solo[0];
    const machine = hub.machines.find((m) => m.id === repo.machineId || m.name === repo.machine);
    const fallbackId = repo.machineId ?? machine?.id ?? repo.machine;
    const scope = repo.machineKey
      ? {
          key: repo.machineKey,
          machineId: repo.machineId ?? fallbackId,
          machineName: repo.machine || machine?.name || fallbackId,
          ...(repo.wsl ? { wsl: repo.wsl } : {}),
        }
      : sample
        ? scopeForSession(hub, sample)
        : {
            key: machineScopeKey(fallbackId, undefined),
            machineId: fallbackId,
            machineName: repo.machine || machine?.name || fallbackId,
          };
    const group = ensure(scope);
    group.repos.push(repo);
  }

  for (const session of solo) {
    const group = ensure(scopeForSession(hub, session));
    group.solo.push(session);
  }

  for (const group of groups.values()) {
    group.projectCount = group.repos.length;
    group.waitingCount = group.repos.reduce((n, repo) => n + repoAskCount(hub, repo), 0)
      + group.solo.filter((s) => asks(hub, s)).length;
    const sessions = group.repos.flatMap((r) => [...repoSmiths(r), ...r.leaders, ...r.solo]);
    group.runningCount = [...sessions, ...group.solo].filter((s) => !s.ended && s.attention === "working").length;
    group.latestAt = Math.max(
      0,
      ...sessions.map((s) => Math.max(s.updatedAt, s.startedAt)),
      ...group.solo.map((s) => Math.max(s.updatedAt, s.startedAt)),
      ...group.repos.map((r) => projectByIdForGroup(hub, r)?.createdAt ?? 0),
    );
    group.repos.sort((a, b) => {
      const ap = projectByIdForGroup(hub, a)?.pinned ? 1 : 0;
      const bp = projectByIdForGroup(hub, b)?.pinned ? 1 : 0;
      return bp - ap || a.project.localeCompare(b.project) || (a.where ?? "").localeCompare(b.where ?? "");
    });
  }

  return [...groups.values()].sort((a, b) =>
    Number(b.online) - Number(a.online)
      || Number(b.local) - Number(a.local)
      || b.latestAt - a.latestAt
      || a.label.localeCompare(b.label));
}

function projectByIdForGroup(hub: HubSnapshot, repo: Repo): ProjectView | undefined {
  return hub.projects.find((p) => p.id === repo.projectId || p.id === repo.key);
}


function isLiveSoloOrOrphaned(hub: HubSnapshot, s: Session): boolean {
  if (!isLiveOrUserTroubled(hub, s) || s.role === "super" || s.role === "worker") return false;
  if (s.role === "solo") return true;
  if (!hub.hub.caps.ledger) return false;
  const key = sessionProjectKey(hub, s);
  return !key || !hub.projects.some((p) => p.id === key);
}

/** Live solo or ungrouped sessions (独行) listed in their own sidebar section, stably ordered. */
export function soloSessionsOf(hub: HubSnapshot, machineId?: string): Session[] {
  const order = machineId
    ? (a: Session, b: Session) => Number(runsOnMachine(b.id, machineId)) - Number(runsOnMachine(a.id, machineId)) || byStart(a, b)
    : byStart;
  return homeSessions(hub).filter((s) => isLiveSoloOrOrphaned(hub, s)).sort(order);
}
