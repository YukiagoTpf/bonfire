import { homeSessions } from "@/model/boards";
import { sessionProjectKey, workersOf } from "@/model/selectors";
import { runsOnMachine } from "@/model/localMachine";
import { hasUserTrouble, isLiveOrUserTroubled } from "@/model/trouble";
import type { HubSnapshot, InteractionView, SessionView as Session } from "@/model/types";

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
  /** Tells it from another repo of the project on the same computer (ui-guidelines 7.7), or from same-named projects across folders/machines. */
  where?: string;
  /** Primary directory path (first project location), used for disambiguation. */
  dir?: string;
  /** Primary Smith (first live Smith in this workspace). */
  smith?: Session;
  /** All live Smiths in this workspace (multiple when a canonical project runs Smiths on more than one computer). */
  smiths?: Session[];
  /** With no live Smith: the one that ran last, ended, so its conversation still opens in the Smith tab (and resumes). */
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

/** Waiting on the user: its own question, user-facing trouble, or for a Leader one of its Workers'. */
export function asks(hub: HubSnapshot, s: Session): boolean {
  if (hasUserTrouble(hub, s)) return true;
  if (s.ended || s.role === "super") return false;
  if (s.attention === "waiting") return true;
  return s.role === "leader" && workerAsks(hub, s).length > 0;
}

/**
 * The rule for who asks, shared by layouts H and I: the session to answer
 * for `s`, as the waiting card reads it. `s` when it asks itself or has
 * actionable trouble; for a Leader that does not but whose Worker does,
 * the Leader with that Worker's card as its escalation, so the answer
 * goes to the card where it lives (model/cards answer()) and the red dot
 * is on the Leader's row (Workers have no rows of their own).
 */
export function askTarget(hub: HubSnapshot, s: Session): { session: Session; worker?: Session } | undefined {
  if (hasUserTrouble(hub, s)) return { session: s };
  if (s.ended || s.role === "super" || s.role === "worker") return undefined;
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
  if (own ? (hasUserTrouble(hub, s) || (!s.ended && s.attention === "waiting")) : asks(hub, s)) return "asks";
  if (s.ended) return "ended";
  if ((s.workers?.failed ?? 0) > 0 || lastTurnFailed(hub, s)) return "error";
  if (s.attention === "working") return "working";
  if (s.attention === "new") return "unseen";
  return "idle";
}

const repoSmiths = (repo: Repo): Session[] => (repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : []);

/** Everything in the repo rolled up: its Keeper(s), its Leaders and their Workers, its solo sessions: the most pressing state of them all (docs/layout.md 12.5). Unreviewed notes/evidence never raise a red dot (4.3). */
export function repoState(hub: HubSnapshot, repo: Repo): IState {
  const all = [...repoSmiths(repo), ...repo.leaders.filter((l) => isLiveOrUserTroubled(hub, l)), ...repo.solo.filter((s) => isLiveOrUserTroubled(hub, s))];
  const workers = repo.leaders.filter((l) => !l.ended).flatMap((l) => workersOf(hub, l.id));
  return mostPressing([...all, ...workers].map((s) => sessionState(hub, s)));
}

/** State inside a project's tree branch (Smiths, live/troubled Leaders, and their Workers; solo sessions live in 「独行」). */
export function projectTreeState(hub: HubSnapshot, repo: Repo): IState {
  const all = [...repoSmiths(repo), ...repo.leaders.filter((l) => isLiveOrUserTroubled(hub, l))];
  const workers = repo.leaders.filter((l) => !l.ended).flatMap((l) => workersOf(hub, l.id));
  return mostPressing([...all, ...workers].map((s) => sessionState(hub, s)));
}

/** Things inside a project's tree branch waiting on the user. */
export function projectTreeAskCount(hub: HubSnapshot, repo: Repo): number {
  const own = [...repoSmiths(repo), ...repo.leaders].filter((s) => isLiveOrUserTroubled(hub, s) && (hasUserTrouble(hub, s) || s.attention === "waiting")).length;
  const fromWorkers = repo.leaders
    .filter((l) => !l.ended && !hasUserTrouble(hub, l) && l.attention !== "waiting")
    .reduce((n, l) => n + workerAsks(hub, l).length, 0);
  const workerTrouble = repo.leaders
    .filter((l) => !l.ended)
    .flatMap((l) => workersOf(hub, l.id))
    .filter((w) => hasUserTrouble(hub, w)).length;
  return own + fromWorkers + workerTrouble;
}

/** Things in the repo to answer, for the screen reader's 「有 2 件要你回答」. */
export function repoAskCount(hub: HubSnapshot, repo: Repo): number {
  const own = [...repoSmiths(repo), ...repo.leaders, ...repo.solo].filter((s) => isLiveOrUserTroubled(hub, s) && (hasUserTrouble(hub, s) || s.attention === "waiting")).length;
  // A Worker's card that its Leader does not pass up itself still counts once.
  const fromWorkers = repo.leaders
    .filter((l) => !l.ended && !hasUserTrouble(hub, l) && l.attention !== "waiting")
    .reduce((n, l) => n + workerAsks(hub, l).length, 0);
  const workerTrouble = repo.leaders
    .filter((l) => !l.ended)
    .flatMap((l) => workersOf(hub, l.id))
    .filter((w) => hasUserTrouble(hub, w)).length;
  return own + fromWorkers + workerTrouble;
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

/** The Smith that started last among `sessions`, all ended (callers ask only when none runs). */
function lastEnded(sessions: Session[]): Session | undefined {
  return sessions.filter((s) => s.role === "keeper").sort(byStart).at(-1);
}

/** Adds a secondary machine/folder qualifier only when canonical projects share the same display name. */
function assignDuplicateProjectWhere(repos: Repo[]) {
  const byName = new Map<string, Repo[]>();
  for (const repo of repos) {
    if (repo.isSolo) continue;
    const group = byName.get(repo.project);
    if (group) group.push(repo);
    else byName.set(repo.project, [repo]);
  }
  for (const group of byName.values()) {
    if (group.length <= 1) continue;
    const machineCounts = new Map<string, number>();
    for (const r of group) machineCounts.set(r.machine, (machineCounts.get(r.machine) ?? 0) + 1);
    const hasDifferentMachines = machineCounts.size > 1;
    for (const r of group) {
      const sameMachineTwins = (machineCounts.get(r.machine) ?? 0) > 1;
      const folderHint = shortDisambiguatingFolder(r.dir);
      if (sameMachineTwins && folderHint) {
        r.where = hasDifferentMachines && r.machine ? `${r.machine} · ${folderHint}` : folderHint;
      } else if (r.machine) {
        r.where = r.machine;
      } else if (folderHint) {
        r.where = folderHint;
      }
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

/**
 * Projects for the IA-1 sidebar tree: one row per project (no machine grouping
 * headers, multi-machine projects merged into one row even on legacy hubs).
 */
export function treeReposOf(hub: HubSnapshot, machineId?: string): Repo[] {
  const home = homeSessions(hub);
  if (hub.hub.caps.ledger) return reposOf({ ...hub, sessions: home }, machineId).filter((r) => !r.isSolo).map((r) => ({ ...r, solo: [] }));
  const order = machineId
    ? (a: Session, b: Session) => Number(runsOnMachine(b.id, machineId)) - Number(runsOnMachine(a.id, machineId)) || byStart(a, b)
    : byStart;
  const sessions = home.filter((s) => s.attention !== "archived" && s.role !== "super" && s.role !== "worker");
  const projects = [...new Set([...hub.projects.map((p) => p.id), ...sessions.map((s) => s.project).filter(Boolean)])];
  return projects.map((project) => {
    const mine = sessions.filter((s) => s.project === project);
    const smiths = mine.filter((s) => s.role === "keeper" && isLiveOrUserTroubled(hub, s)).sort(order);
    const leaders = mine.filter((s) => s.role === "leader").sort(order);
    const known = hub.projects.find((p) => p.id === project);
    const machines = [...new Set([...(known?.machines ?? []), ...mine.map((s) => s.machine).filter(Boolean)])];
    return {
      key: project,
      base: project,
      project,
      machine: machines.join(" · "),
      smith: smiths[0],
      smiths,
      lastSmith: smiths.length === 0 ? lastEnded(mine) : undefined,
      leaders,
      solo: [],
    };
  });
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
