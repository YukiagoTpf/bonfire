import { homeSessions } from "@/model/boards";
import { keeperHome, projectById, sessionProjectKey } from "@/model/selectors";
import type { HubSnapshot, SessionView as Session } from "@/model/types";

import { askTarget } from "../layoutI/model";

export interface ProjectBranch {
  /** Canonical Project.id when hub has `ledger`, else legacy project name. */
  projectId: string;
  /** Display name of the project. */
  project: string;
  keepers: Array<{ keeper: Session; leaders: Session[] }>;
  /** Leaders whose Keeper is gone. */
  orphans: Session[];
}

const running = (s: Session) => !s.ended && s.attention !== "archived";
// When the Leader started, not its turn: a new turn must not move the row (ui-guidelines 7.10), as layout I's model.ts.
const byStart = (a: Session, b: Session) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);

/**
 * Project → Keeper → its running Leaders. The order never follows state,
 * so a row stays where it first was (ui-guidelines 7.10): projects as
 * keeperHome orders the Smiths (pinned first, then by name), Leaders by
 * when they started. On a `ledger` hub, groups strictly by `projectId`
 * (empty `projectId` stays in 「独行」, docs/layout.md §12.7).
 */
export function fleetBranches(snapshot: HubSnapshot): ProjectBranch[] {
  const keepers = keeperHome(snapshot).keepers;
  const leaders = homeSessions(snapshot).filter((s) => s.role === "leader" && running(s)).sort(byStart);
  const keyOf = (s: Session) => sessionProjectKey(snapshot, s);
  const nameOfKey = (key: string) => projectById(snapshot, key)?.name ?? key;

  const keeperKeys = keepers.map(keyOf).filter((k): k is string => Boolean(k));
  const leaderKeys = leaders
    .map(keyOf)
    .filter((k): k is string => Boolean(k))
    .sort((a, b) => nameOfKey(a).localeCompare(nameOfKey(b)));
  const order = [...new Set([...keeperKeys, ...leaderKeys])];

  return order.map((projectId) => {
    const own = keepers.filter((k) => keyOf(k) === projectId);
    const ids = new Set(own.map((k) => k.id));
    return {
      projectId,
      project: nameOfKey(projectId),
      keepers: own.map((keeper) => ({ keeper, leaders: leaders.filter((l) => l.parentId === keeper.id) })),
      orphans: leaders.filter((l) => keyOf(l) === projectId && !ids.has(l.parentId ?? "")),
    };
  });
}

/** Each project's live Leaders, by when they started, so a row stays where it first was (7.10); waiting ones stay in place too. */
export function leaderGroups(hub: HubSnapshot, only?: string | null): Array<{ projectId: string; project: string; leaders: Session[] }> {
  return fleetBranches(hub)
    .filter((b) => !only || b.projectId === only || b.project === only)
    .map((b) => ({ projectId: b.projectId, project: b.project, leaders: [...b.keepers.flatMap((k) => k.leaders), ...b.orphans] }))
    .filter((g) => g.leaders.length > 0);
}

export interface SoloSplit {
  asking: Session[];
  folded: Session[];
}

/**
 * The live solo sessions, split for layout H's Agents page (docs/layout.md
 * 12.3, 12.7): those that wait on the user get a row of their own, by when they
 * started (7.10); every other one, new or unread ones too, folds into the
 * one 「独行 · N 个会话」 row.
 */
export function soloSplit(snapshot: HubSnapshot, asks: (s: Session) => boolean = (s) => askTarget(snapshot, s) !== undefined): SoloSplit {
  const solo = homeSessions(snapshot).filter((s) => s.role === "solo" && running(s)).sort(byStart);
  return { asking: solo.filter(asks), folded: solo.filter((s) => !asks(s)) };
}

/** The N of 「独行 · N 个会话 ›」 (docs/layout.md 12.3): every live solo session, the asking ones too, since the row opens the whole list. */
export function soloCount(split: SoloSplit): number {
  return split.asking.length + split.folded.length;
}

/**
 * The split while the pointer or the focus is in the group (7.10): the
 * rows that asked stay where they were, also one that stopped asking; one
 * that starts asking comes in after them, so nothing under the pointer
 * moves. An ended one goes. `keep`: the asking rows' ids when it began;
 * none, the live split.
 */
export function steadySplit(live: SoloSplit, keep: readonly string[] | null): SoloSplit {
  if (!keep) return live;
  const all = new Map([...live.asking, ...live.folded].map((s) => [s.id, s]));
  const kept = keep.flatMap((id) => all.get(id) ?? []);
  const held = new Set(kept.map((s) => s.id));
  const asking = [...kept, ...live.asking.filter((s) => !held.has(s.id))];
  const shown = new Set(asking.map((s) => s.id));
  return { asking, folded: live.folded.filter((s) => !shown.has(s.id)) };
}
