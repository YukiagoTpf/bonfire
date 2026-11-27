import { keeperHome } from "@/model/selectors";
import type { HubSnapshot, SessionView as Session } from "@/model/types";

export interface ProjectBranch {
  project: string;
  keepers: Array<{ keeper: Session; leaders: Session[] }>;
  /** Leaders whose Smith is gone. */
  orphans: Session[];
}

const running = (s: Session) => !s.ended && s.attention !== "archived";
// When the Leader started, not its turn: a new turn must not move the row (ui-guidelines 7.10), as layout I's model.ts.
const byStart = (a: Session, b: Session) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);

/**
 * Project → Smith → its running Leaders. The order never follows state,
 * so a row stays where it first was (ui-guidelines 7.10): projects as
 * keeperHome orders the Smiths (pinned first, then by name), Leaders by
 * when they started.
 */
export function fleetBranches(snapshot: HubSnapshot): ProjectBranch[] {
  const keepers = keeperHome(snapshot).keepers;
  const leaders = snapshot.sessions.filter((s) => s.role === "leader" && running(s)).sort(byStart);
  const order = [...new Set([...keepers.map((k) => k.project), ...leaders.map((l) => l.project).sort()])];
  return order.map((project) => {
    const own = keepers.filter((k) => k.project === project);
    const ids = new Set(own.map((k) => k.id));
    return {
      project,
      keepers: own.map((keeper) => ({ keeper, leaders: leaders.filter((l) => l.parentId === keeper.id) })),
      orphans: leaders.filter((l) => l.project === project && !ids.has(l.parentId ?? "")),
    };
  });
}
