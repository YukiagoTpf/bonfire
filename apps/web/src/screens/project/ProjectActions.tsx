import { useState } from "react";

import { useHub } from "@/model/hub";
import { NAMES } from "@/model/names";
import { isListed, projectKeepers, sessionName, sessionProjectKey } from "@/model/selectors";
import type { ProjectView, SessionView as Session } from "@/model/types";
import { Card } from "@/ui/Card";
import { Disclosure } from "@/ui/Disclosure";
import { ListRow } from "@/ui/ListRow";
import { SectionHeader } from "@/ui/SectionHeader";

import { LeaderRow, SmithRow, SoloRow, type AskControls } from "../main/layoutH/rows";
import type { OpenSession } from "../main/parts";

export { ProjectMenuItems, RemoveProjectDialog, RenameProjectSheet, type ProjectActionSheet } from "./ProjectDialogs";

const byStart = (a: Session, b: Session) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);
const live = (s: Session) => isListed(s) && s.role !== "worker" && s.role !== "super";

/** Sessions tab for Layout H ProjectPage (Keeper, Leaders, Solo, Ended). */
export function ProjectSessionsTab({
  project,
  asks,
  onOpen,
}: {
  project: ProjectView;
  asks: AskControls;
  onOpen: OpenSession;
}) {
  const hub = useHub();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const keepers = projectKeepers(hub, project.id);
  const mine = hub.sessions.filter((s) => !s.paneUnverified && sessionProjectKey(hub, s) === project.id);
  const leaders = mine.filter((s) => s.role === "leader" && live(s)).sort(byStart);
  const solo = mine.filter((s) => s.role === "solo" && live(s)).sort(byStart);
  const ended = mine.filter((s) => s.role !== "worker" && s.role !== "super" && s.ended).sort((a, b) => b.updatedAt - a.updatedAt);

  return (
    <div className="flex flex-col gap-6">
      {keepers.length > 0 ? (
        <Card padding="none">
          <ul className="divide-y divide-border">
            {keepers.map((k) => (
              <li key={k.id}>
                <SmithRow
                  keeper={k}
                  asks={asks}
                  onOpen={onOpen}
                  dispatching={dispatchTo === k.id}
                  onDispatch={(on) => setDispatchTo(on ? k.id : null)}
                />
              </li>
            ))}
          </ul>
        </Card>
      ) : (
        <p className="px-1 text-sm text-secondary">{`还没有 ${NAMES.keeper(project.name)}。派活给它时会开一个。`}</p>
      )}

      {leaders.length > 0 ? (
        <section aria-label="Leader" className="flex flex-col gap-2">
          <SectionHeader inset title="Leader" />
          <Card padding="none">
            <ul className="divide-y divide-border">
              {leaders.map((l) => (
                <li key={l.id}>
                  <LeaderRow leader={l} asks={asks} onOpen={onOpen} />
                </li>
              ))}
            </ul>
          </Card>
        </section>
      ) : null}

      {solo.length > 0 ? (
        <section aria-label="其他会话" className="flex flex-col gap-2">
          <SectionHeader inset title="其他会话" />
          <Card padding="none">
            <ul className="divide-y divide-border">
              {solo.map((s) => (
                <li key={s.id}>
                  <SoloRow session={s} asks={asks} onOpen={onOpen} />
                </li>
              ))}
            </ul>
          </Card>
        </section>
      ) : null}

      <EndedSessionsDisclosure sessions={ended} onOpen={onOpen} />
    </div>
  );
}

/** Ended sessions folded at bottom of ProjectPage (Layout H 「会话」 and Layout I 「项目」 tab). */
export function EndedSessionsDisclosure({ sessions, onOpen }: { sessions: readonly Session[]; onOpen: OpenSession }) {
  if (sessions.length === 0) return null;
  return (
    <Disclosure summary={<span>{`已完成 ${sessions.length} 个`}</span>}>
      <Card padding="none">
        <ul aria-label="已结束的会话" className="divide-y divide-border">
          {sessions.map((s) => (
            <li key={s.id}>
              <ListRow
                title={sessionName(s)}
                subtitle={s.brief?.outcome || s.machine}
                chevron
                label={`已结束会话 ${sessionName(s)}`}
                onOpen={() => onOpen(s.id)}
              />
            </li>
          ))}
        </ul>
      </Card>
    </Disclosure>
  );
}
