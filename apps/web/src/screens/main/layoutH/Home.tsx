import { useRef, useState } from "react";

import { useHub } from "@/model/hub";
import { keeperHome } from "@/model/selectors";
import type { HubSnapshot, SessionView as Session } from "@/model/types";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { ProjectAvatar } from "@/ui/Avatar";
import { ListRow } from "@/ui/ListRow";
import { SectionHeader } from "@/ui/SectionHeader";

import { ConnectionLine, type OpenSession } from "../parts";
import { fleetBranches, soloCount, soloSplit, steadySplit } from "./fleet";
import { LeaderRow, SmithRow, SoloRow, type AskControls } from "./rows";
import { Rise, useArrived } from "./Rise";
import { HOME_PAGE } from "./TopBar";
import { asksUser } from "./useAsks";
import { useInside } from "./useInside";

/** A project's Leaders shown before 「还有 N 个」. */
const FOLD_AFTER = 3;

/** Each project's live Leaders, by when they started, so a row stays where it first was (7.10); waiting ones stay in place too. */
export function leaderGroups(hub: HubSnapshot, only?: string | null): Array<{ project: string; leaders: Session[] }> {
  return fleetBranches(hub)
    .filter((b) => !only || b.project === only)
    .map((b) => ({ project: b.project, leaders: [...b.keepers.flatMap((k) => k.leaders), ...b.orphans] }))
    .filter((g) => g.leaders.length > 0);
}

/** No sessions anywhere but the Fire Keeper. */
export function nothingAtAll(hub: HubSnapshot): boolean {
  return hub.sessions.every((s) => s.role === "super" || s.role === "worker" || s.ended);
}

/** The whole hub is empty: say so, and the one next step (5.1, 1.6). */
export function NoSessionsH({ onDispatch }: { onDispatch: () => void }) {
  return (
    <EmptyState
      title="还没有会话"
      detail="派活给一个 Smith，它会拆成任务、开会话。"
      action={
        <Button variant="primary" onClick={onDispatch}>
          派活
        </Button>
      }
    />
  );
}

/**
 * 独行 (docs/layout.md 12.3): a solo session that waits on the user has a
 * row of its own, with its red dot, answered right there like the
 * Smiths' and the Leaders'; every other one, new or unread ones too, stays
 * folded in the one row 「独行 · N 个会话 ›」, which opens the whole list:
 * N counts them all, and it has no red dot. Nothing when there is none.
 * A row the user is on stays (held), and while the pointer or the focus
 * is in the group the rows keep the order they had (7.10).
 */
export function SoloGroup({ asks, onOpen, onSolo, selectedId }: { asks: AskControls; onOpen: OpenSession; onSolo: () => void; selectedId?: string }) {
  const hub = useHub();
  const live = soloSplit(hub, (s) => asks.askOf(s) !== undefined || asks.held(s.id));
  // While the pointer or the focus is in the group its rows stay put (7.10): the order they had then.
  const group = useRef<HTMLElement>(null);
  const inside = useInside(group);
  const [keep, setKeep] = useState<string[] | null>(null);
  if (inside && !keep) setKeep(live.asking.map((s) => s.id));
  if (!inside && keep) setKeep(null);
  const { asking, folded } = steadySplit(live, inside ? keep : null);
  const count = soloCount({ asking, folded });
  if (count === 0) return null;
  return (
    <section ref={group} aria-label="独行">
      <Card padding="none" elevated>
        <ul className="divide-y divide-border">
          {asking.map((s) => (
            <li key={s.id}>
              <SoloRow session={s} asks={asks} onOpen={onOpen} selected={s.id === selectedId} />
            </li>
          ))}
          {/* The whole list, the asking ones too; no red dot of its own: those rows above have theirs. */}
          <li>
            <ListRow title={`独行 · ${count} 个会话`} chevron label={`独行，${count} 个会话`} onOpen={onSolo} />
          </li>
        </ul>
      </Card>
    </section>
  );
}

/**
 * Layout H's Agents page on a phone (docs/layout.md section 12): every
 * Smith with its 「派活」, then the running
 * Leaders by project in two lines, then 独行: a row for each solo session that
 * asks, the rest in one row. What asks has a
 * red dot on its own row and opens right there; nothing is listed twice.
 */
export function PhoneHome({ asks, onOpen, onSolo, onDispatch }: { asks: AskControls; onOpen: OpenSession; onSolo: () => void; onDispatch: () => void }) {
  const hub = useHub();
  const keepers = keeperHome(hub).keepers;
  const groups = leaderGroups(hub);
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const [unfolded, setUnfolded] = useState<ReadonlySet<string>>(new Set());
  const empty = nothingAtAll(hub);
  const arrived = useArrived(HOME_PAGE);
  // The groups' order on the page, for their rise one after another.
  const first = keepers.length ? 1 : 0;

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <ConnectionLine />
      <div className="min-h-0 flex-1 overflow-y-auto pt-2 pb-6">
        <div className="flex flex-col gap-3 px-3">
          {keepers.length ? (
            <Rise arrived={arrived} index={0}>
              <section aria-label="Smith" className="flex flex-col gap-2">
                <SectionHeader inset title="Smith" />
                <Card padding="none" elevated>
                  <ul className="divide-y divide-border">
                    {keepers.map((k) => (
                      <li key={k.id}>
                        <SmithRow keeper={k} asks={asks} onOpen={onOpen} dispatching={dispatchTo === k.id} onDispatch={(on) => setDispatchTo(on ? k.id : null)} />
                      </li>
                    ))}
                  </ul>
                </Card>
              </section>
            </Rise>
          ) : null}

          {groups.map((group, index) => {
            const all = unfolded.has(group.project);
            // A Leader that asks is never folded away: its red dot must show.
            const shown = all ? group.leaders : group.leaders.filter((l, i) => i < FOLD_AFTER || asksUser(hub, l));
            const more = group.leaders.length - shown.length;
            return (
              <Rise key={group.project} arrived={arrived} index={first + index}>
                <section aria-label={`${group.project} 的 Leader`} className="flex flex-col gap-2">
                  <ProjectHeading project={group.project} trailing={index === 0 ? "在跑的 Leader" : undefined} />
                  <Card padding="none" elevated>
                    <ul className="divide-y divide-border">
                      {shown.map((l) => (
                        <li key={l.id}>
                          <LeaderRow leader={l} asks={asks} onOpen={onOpen} />
                        </li>
                      ))}
                      {more > 0 ? (
                        <li>
                          <ListRow title={`还有 ${more} 个`} chevron label={`${group.project} 还有 ${more} 个 Leader`} onOpen={() => setUnfolded((now) => new Set(now).add(group.project))} />
                        </li>
                      ) : null}
                    </ul>
                  </Card>
                </section>
              </Rise>
            );
          })}

          {empty ? <NoSessionsH onDispatch={onDispatch} /> : null}

          <Rise arrived={arrived} index={first + groups.length}>
            <div className="pt-1">
              <SoloGroup asks={asks} onOpen={onOpen} onSolo={onSolo} />
            </div>
          </Rise>
        </div>
      </div>
    </div>
  );
}

/**
 * A project's group title on the home: the project's colour as a small
 * tile, then its name; otherwise as SectionHeader (small, secondary, one
 * colour for every group, 7.3).
 */
function ProjectHeading({ project, trailing }: { project: string; trailing?: string }) {
  return (
    <div className="flex min-h-8 items-center gap-2 px-1 pt-3">
      <ProjectAvatar project={project} size="xs" />
      <h2 tabIndex={-1} className="min-w-0 flex-1 truncate text-xs text-secondary outline-none">
        {project}
      </h2>
      {trailing ? <span className="shrink-0 text-xs text-secondary">{trailing}</span> : null}
    </div>
  );
}
