import { workersOf } from "@/model/selectors";
import type { HubSnapshot, InteractionView, SessionView as Session } from "@/model/types";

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

/** A repo: a project on the computer its Smith runs on, with the Smith's Leaders and the project's solo sessions there. */
export interface Repo {
  /**
   * Unique among the repos and steady while it is open: project@computer
   * (`base`); a second Smith of the project on that computer adds its
   * directory (its id when it has none). So a Smith that stops or comes
   * back with a new id leaves the key as it was.
   */
  key: string;
  /** project@computer. */
  base: string;
  project: string;
  machine: string;
  /** Tells it from another repo of the project on the same computer (ui-guidelines 7.7): its directory's last part. */
  where?: string;
  smith?: Session;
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

/** Waiting on the user: its own question, or for a Leader one of its Workers'. */
export function asks(hub: HubSnapshot, s: Session): boolean {
  if (s.ended || s.role === "super") return false;
  if (s.attention === "waiting") return true;
  return s.role === "leader" && workerAsks(hub, s).length > 0;
}

/**
 * The rule for who asks, shared by layouts H and I: the session to answer
 * for `s`, as the waiting card reads it. `s` when it asks itself; for a
 * Leader that does not but whose Worker does, the Leader with that
 * Worker's card as its escalation, so the answer goes to the card where it
 * lives (model/cards answer()) and the red dot is on the Leader's row
 * (Workers have no rows of their own).
 */
export function askTarget(hub: HubSnapshot, s: Session): { session: Session; worker?: Session } | undefined {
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
  if (s.ended) return "ended";
  if (own ? s.attention === "waiting" : asks(hub, s)) return "asks";
  if ((s.workers?.failed ?? 0) > 0 || lastTurnFailed(hub, s)) return "error";
  if (s.attention === "working") return "working";
  if (s.attention === "new") return "unseen";
  return "idle";
}

/** Everything in the repo rolled up: its Smith, its Leaders and their Workers, its solo sessions: the most pressing state of them all (docs/layout.md 12.5). */
export function repoState(hub: HubSnapshot, repo: Repo): IState {
  const all = [...(repo.smith ? [repo.smith] : []), ...repo.leaders.filter((l) => !l.ended), ...repo.solo.filter((s) => !s.ended)];
  const workers = repo.leaders.filter((l) => !l.ended).flatMap((l) => workersOf(hub, l.id));
  return mostPressing([...all, ...workers].map((s) => sessionState(hub, s)));
}

/** Things in the repo to answer, for the screen reader's 「有 2 件要你回答」. */
export function repoAskCount(hub: HubSnapshot, repo: Repo): number {
  const own = [...(repo.smith ? [repo.smith] : []), ...repo.leaders, ...repo.solo].filter((s) => !s.ended && s.attention === "waiting").length;
  // A Worker's card that its Leader does not pass up itself still counts once.
  const fromWorkers = repo.leaders
    .filter((l) => !l.ended && l.attention !== "waiting")
    .reduce((n, l) => n + workerAsks(hub, l).length, 0);
  return own + fromWorkers;
}

const byStart = (a: Session, b: Session) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);

/**
 * The repos, as the sidebar lists them: a project once per computer its
 * Smith runs on; a project with no Smith once, on the computer its
 * sessions (or the project) say. Leaders go to the Smith that opened
 * them; solo sessions to the repo on their computer, else the first.
 */
export function reposOf(hub: HubSnapshot): Repo[] {
  const sessions = hub.sessions.filter((s) => s.attention !== "archived" && s.role !== "super");
  const projects = [...new Set([...hub.projects.map((p) => p.id), ...sessions.map((s) => s.project).filter(Boolean)])];
  const out: Repo[] = [];
  for (const project of projects) {
    const mine = sessions.filter((s) => s.project === project);
    const smiths = mine.filter((s) => s.role === "keeper" && !s.ended).sort(byStart);
    const leaders = mine.filter((s) => s.role === "leader").sort(byStart);
    const solo = mine.filter((s) => s.role === "solo").sort(byStart);
    if (smiths.length === 0) {
      // Where its last Smith ran, so the repo that Smith had open keeps its key.
      const lastSmith = mine.filter((s) => s.role === "keeper").sort(byStart).at(-1);
      const machine = lastSmith?.machine ?? mine[0]?.machine ?? hub.projects.find((p) => p.id === project)?.machines[0] ?? "";
      const base = `${project}@${machine}`;
      out.push({ key: base, base, project, machine, leaders, solo });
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
        // The first Smith on a computer keeps project@computer; a second (another checkout) adds its directory.
        key: nth === 0 ? base : `${base}@${smith.cwd ?? smith.id}`,
        base,
        where: twins.length > 1 ? dirTail(smith.cwd) ?? `#${nth + 1}` : undefined,
        project,
        machine: smith.machine,
        smith,
        leaders: leaders.filter(owns),
        solo: solo.filter((s) => s.machine === smith.machine || (first && !smiths.some((k) => k.machine === s.machine))),
      });
    }
  }
  return out;
}

/** A directory's last part: "/home/me/acme-api-2" → "acme-api-2". */
function dirTail(dir: string | undefined): string | undefined {
  return dir?.replace(/[\\/]+$/u, "").split(/[\\/]/u).at(-1) || undefined;
}

/**
 * The repo `key` names, also when its key moved (a second Smith became
 * the first, the repo lost its last Smith): one with the same
 * project@computer, the one holding `sessions` (the open tabs) first.
 */
export function findRepo(repos: Repo[], key: string | undefined, sessions: readonly string[] = []): Repo | undefined {
  if (!key) return undefined;
  const exact = repos.find((r) => r.key === key);
  if (exact) return exact;
  const same = repos.filter((r) => key === r.base || key.startsWith(`${r.base}@`));
  const holds = (r: Repo) => sessions.some((id) => r.smith?.id === id || r.leaders.some((l) => l.id === id) || r.solo.some((x) => x.id === id));
  return same.find(holds) ?? same[0];
}

/** The repos by computer, the computers in the hub's order, then any only the sessions name. */
export function reposByMachine(hub: HubSnapshot): Array<{ machine: string; online: boolean; repos: Repo[] }> {
  const repos = reposOf(hub);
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
  return repos.find((r) => r.smith?.id === target.id || r.leaders.some((l) => l.id === target.id) || r.solo.some((x) => x.id === target.id));
}

/** Live Leaders: the count beside a repo's name. */
export function runningLeaders(repo: Repo): number {
  return repo.leaders.filter((l) => !l.ended).length;
}
