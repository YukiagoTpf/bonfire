// What layout F groups and picks, worked out from the hub's state. Pure.

import { escalationCard } from "@/model/cards";
import { isListed, keeperHome, keeperName, projectKeepers } from "@/model/selectors";
import type { HubSnapshot, InteractionView, SessionView } from "@/model/types";

const live = (s: SessionView) => !s.ended && s.attention !== "archived";

/**
 * The project whose team moved last (its Keeper or one of its Leaders):
 * the quick-dispatch chip's default. Read once when the page opens, so it
 * does not change under the user's hand.
 */
export function recentProject(hub: HubSnapshot): string | undefined {
  let best: { project: string; at: number } | undefined;
  for (const s of hub.sessions) {
    if (!live(s) || (s.role !== "keeper" && s.role !== "leader") || !s.project) continue;
    if (!best || s.updatedAt > best.at) best = { project: s.project, at: s.updatedAt };
  }
  return best?.project ?? hub.projects[0]?.id;
}

export interface DispatchTarget {
  project: string;
  /** The Keeper a message goes to; none: one would be opened. */
  keeper?: SessionView;
  /** Where that Keeper runs, or where one would be opened. */
  machine: string;
}

/** Every project, the pinned first, then by name: a menu that keeps its order. */
export function dispatchTargets(hub: HubSnapshot): DispatchTarget[] {
  return [...hub.projects]
    .sort((a, b) => Number(Boolean(b.pinned)) - Number(Boolean(a.pinned)) || a.name.localeCompare(b.name))
    .map((p) => {
      const keeper = projectKeepers(hub, p.id)[0];
      return { project: p.id, keeper, machine: keeper?.machine ?? p.machines[0] ?? hub.machines[0]?.name ?? "" };
    });
}

export interface KeeperGroup {
  /** None: Leaders whose Keeper is gone. */
  keeper?: SessionView;
  project: string;
  /** Every live Leader under it, waiting ones too, by when they started: rows stay put (ui-guidelines 7.10). */
  leaders: SessionView[];
}

/** The desktop's middle column: each Keeper with its Leaders, in the home page's Keeper order. */
export function keeperGroups(hub: HubSnapshot): KeeperGroup[] {
  const home = keeperHome(hub);
  const leaders = hub.sessions.filter((s) => s.role === "leader" && live(s)).sort((a, b) => a.startedAt - b.startedAt || a.id.localeCompare(b.id));
  const groups: KeeperGroup[] = home.keepers.map((k) => ({ keeper: k, project: k.project, leaders: leaders.filter((l) => l.parentId === k.id) }));
  const placed = new Set(groups.flatMap((g) => g.leaders.map((l) => l.id)));
  const orphans = new Map<string, SessionView[]>();
  for (const l of leaders) if (!placed.has(l.id)) orphans.set(l.project, [...(orphans.get(l.project) ?? []), l]);
  for (const [project, list] of orphans) groups.push({ project, leaders: list });
  return groups;
}

const PULSE_RANK: Record<SessionView["attention"], number> = { working: 0, waiting: 1, new: 2, quiet: 3, archived: 4 };

/**
 * A Keeper's live Leaders for its pulse card: the running ones first (what
 * the card is for; the waiting ones are also under 等你), then waiting,
 * new, idle; within each, by start.
 */
export function projectLeaders(hub: HubSnapshot, keeper: SessionView): SessionView[] {
  return hub.sessions
    .filter((s) => s.role === "leader" && s.parentId === keeper.id && live(s))
    .sort((a, b) => PULSE_RANK[a.attention] - PULSE_RANK[b.attention] || a.startedAt - b.startedAt || a.id.localeCompare(b.id));
}

export type WaitingKind = InteractionView["kind"] | "ask";

/** What a waiting session asks for: a permission, a question, a plan, a choice, or a question with no card. */
export function waitingKind(hub: HubSnapshot, s: SessionView): WaitingKind {
  const card = escalationCard(hub, s);
  return card?.state === "pending" ? card.kind : "ask";
}

/** The pending permission a waiting session asks for, if that is what it asks. */
export function pendingPermission(hub: HubSnapshot, s: SessionView): Extract<InteractionView, { kind: "permission" }> | undefined {
  const card = escalationCard(hub, s);
  return card?.kind === "permission" && card.state === "pending" ? card : undefined;
}

/** A Leader done with its work and waiting to be checked: 验收. */
export function readyForReview(s: SessionView): boolean {
  return s.attention === "new" || (s.attention === "quiet" && Boolean(s.brief?.outcome));
}

/** A waiting item's short name on a chip: the Keeper's name or the goal. */
export function waitingTitle(hub: HubSnapshot, s: SessionView): string {
  if (s.role === "keeper") return keeperName(hub, s);
  return s.brief?.goal || s.title;
}

/** 独行 that are listed and not waiting (those are under 等你). */
export function soloRest(hub: HubSnapshot): SessionView[] {
  return keeperHome(hub).solo.filter(isListed);
}
