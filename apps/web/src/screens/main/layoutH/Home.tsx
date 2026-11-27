import { useState } from "react";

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
import { fleetBranches } from "../layoutE/FleetTree";
import { AskDot, LeaderRow, SmithRow, type AskControls } from "./rows";
import { Rise, useArrived } from "./Rise";
import { HOME_PAGE } from "./TopBar";
import { askSpoken, asksUser } from "./useAsks";

/** A project's Leaders shown before 「还有 N 个」 (layout E's phone). */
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

/** 独行 in one row; a red dot when one of them asks. */
export function SoloEntry({ onSolo }: { onSolo: () => void }) {
  const hub = useHub();
  const solo = hub.sessions.filter((s) => s.role === "solo" && !s.ended && s.attention !== "archived");
  if (solo.length === 0) return null;
  const asks = solo.filter(asksUser).length;
  return (
    <Card padding="none" elevated>
      <ListRow
        title={
          <>
            {`独行 · ${solo.length} 个会话`}
            {asks ? (
              <span className="ml-1.5">
                <AskDot inline />
              </span>
            ) : null}
          </>
        }
        chevron
        label={`独行，${solo.length} 个会话${asks ? `，${askSpoken(asks)}` : ""}`}
        onOpen={onSolo}
      />
    </Card>
  );
}

/**
 * Layout H's home on a phone (discussion 20; layout E's phone without its
 * 等你 strip and tabs): every Smith with its 「派活」, then the running
 * Leaders by project in two lines, then 独行 in one row. What asks has a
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
            const shown = all ? group.leaders : group.leaders.filter((l, i) => i < FOLD_AFTER || asksUser(l));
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
              <SoloEntry onSolo={onSolo} />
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
