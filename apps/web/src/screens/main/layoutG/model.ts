// Layout G's pages: one per Keeper (a repo), each with what waits on the
// user there and the Leaders it sent out. Pure, so it can be tested; the
// hub will compute most of this later (docs/redesign.md 11.2).

import { byAttention, isListed, keeperHome, keeperWhere, leadersOf } from "@/model/selectors";
import type { HubSnapshot, SessionView } from "@/model/types";

export interface RepoPage {
  /** The Keeper's id, or `project:<id>` for a project with sessions but no Keeper yet. */
  key: string;
  project: string;
  keeper?: SessionView;
  /** Where the Keeper runs when its project has several (never cut, ui-guidelines 7.7). */
  where?: string;
  /** Its own question, its Leaders' and the project's solo sessions that wait, longest first. */
  waiting: SessionView[];
  /** Its Leaders that are not waiting (those are under waiting, 0.4). */
  leaders: SessionView[];
  /** The project's solo sessions that are not waiting. */
  solo: SessionView[];
}

/**
 * The pages from left to right: in keeperHome's order (pinned projects
 * first, then by name and computer), never by state, so a page stays
 * where the user left it (ui-guidelines 7.10). A project with several
 * Keepers gets a page for each; its solo sessions go on the first.
 */
export function repoPages(snapshot: HubSnapshot): RepoPage[] {
  const home = keeperHome(snapshot);
  const pages: RepoPage[] = home.keepers.map((keeper) => ({
    key: keeper.id,
    project: keeper.project,
    keeper,
    where: keeperWhere(snapshot, keeper),
    waiting: [],
    leaders: leadersOf(snapshot, keeper.id).filter((l) => l.attention !== "waiting"),
    solo: [],
  }));
  const firstOf = new Map<string, RepoPage>();
  for (const page of pages) if (!firstOf.has(page.project)) firstOf.set(page.project, page);
  // Projects with listed sessions but no Keeper: a page of their own, after the others.
  const rest = [...new Set(snapshot.sessions.filter((s) => isListed(s) && s.project && !firstOf.has(s.project)).map((s) => s.project))].sort();
  for (const project of rest) {
    const page: RepoPage = { key: `project:${project}`, project, waiting: [], leaders: [], solo: [] };
    pages.push(page);
    firstOf.set(project, page);
  }
  const byKey = new Map(pages.map((p) => [p.key, p] as const));
  for (const s of home.waiting) {
    const page = s.role === "keeper" ? byKey.get(s.id) : s.role === "leader" && s.parentId ? (byKey.get(s.parentId) ?? firstOf.get(s.project)) : firstOf.get(s.project);
    page?.waiting.push(s);
  }
  for (const s of home.solo) firstOf.get(s.project)?.solo.push(s);
  for (const page of pages) page.solo.sort(byAttention);
  return pages;
}

/** How many wait on pages other than `current`, and the next such page after it, wrapping round. */
export function elsewhere(pages: readonly RepoPage[], current: number): { count: number; next?: number } {
  let count = 0;
  let next: number | undefined;
  for (let step = 1; step < pages.length; step++) {
    const i = (current + step) % pages.length;
    const n = pages[i]?.waiting.length ?? 0;
    count += n;
    if (n && next === undefined) next = i;
  }
  return { count, next };
}

/** The page a session belongs on: its own (a Keeper), its Keeper's (a Leader), else its project's first. */
export function pageOf(pages: readonly RepoPage[], session: SessionView | undefined): number {
  if (!session) return -1;
  const own = pages.findIndex((p) => p.key === session.id || (session.parentId !== undefined && p.key === session.parentId));
  return own >= 0 ? own : pages.findIndex((p) => p.project === session.project);
}

/** The PC's left column: every running Leader, under its Keeper, by page. Waiting ones too: they are in the queue and here. */
export function fleet(snapshot: HubSnapshot, pages: readonly RepoPage[]): Array<{ page: RepoPage; leaders: SessionView[] }> {
  return pages.map((page) => ({ page, leaders: page.keeper ? leadersOf(snapshot, page.keeper.id) : [] }));
}
