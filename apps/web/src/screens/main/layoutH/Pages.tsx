import { useState } from "react";

import { useHub } from "@/model/hub";
import { isListed, projectKeepers } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ATTENTION_WORD } from "@/model/words";
import { NAMES } from "@/model/names";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateLabel } from "@/ui/StatusDot";

import { ManagePage, SubPage } from "../ManagePage";
import type { OpenSession } from "../parts";
import { LeaderRow, SmithRow, SoloRow, type AskControls } from "./rows";
import type { Route } from "./Sidebar";

const live = (s: Session) => isListed(s) && s.role !== "worker" && s.role !== "super";
const byStart = (a: Session, b: Session) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);

/** A session in the right kind of row: a Smith with 「派活」, a Leader in two lines, the rest as solo rows. */
function AnyRow({ session, asks, onOpen, dispatchTo, onDispatchTo }: { session: Session; asks: AskControls; onOpen: OpenSession; dispatchTo: string | null; onDispatchTo: (id: string | null) => void }) {
  if (session.role === "keeper") return <SmithRow keeper={session} asks={asks} onOpen={onOpen} dispatching={dispatchTo === session.id} onDispatch={(on) => onDispatchTo(on ? session.id : null)} />;
  if (session.role === "leader") return <LeaderRow leader={session} asks={asks} onOpen={onOpen} project />;
  return <SoloRow session={session} asks={asks} onOpen={onOpen} />;
}

/** A group of rows on a card, under a title; none when empty (5.1). */
function Group({ title, sessions, ...rest }: { title?: string; sessions: Session[]; asks: AskControls; onOpen: OpenSession; dispatchTo: string | null; onDispatchTo: (id: string | null) => void }) {
  if (sessions.length === 0) return null;
  return (
    <section aria-label={title} className="flex flex-col gap-2">
      {title ? <SectionHeader inset title={title} /> : null}
      <Card padding="none">
        <ul className="divide-y divide-border">
          {sessions.map((s) => (
            <li key={s.id}>
              <AnyRow session={s} {...rest} />
            </li>
          ))}
        </ul>
      </Card>
    </section>
  );
}

/** A project: its Smith(s), its Leaders, its solo sessions (docs/layout.md 11.4). */
function ProjectPage({ project, asks, onOpen, onBack, short }: { project: string; asks: AskControls; onOpen: OpenSession; onBack: () => void; short: boolean }) {
  const hub = useHub();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const keepers = projectKeepers(hub, project);
  const leaders = hub.sessions.filter((s) => s.project === project && s.role === "leader" && live(s)).sort(byStart);
  const solo = hub.sessions.filter((s) => s.project === project && s.role === "solo" && live(s)).sort(byStart);
  const shared = { asks, onOpen, dispatchTo, onDispatchTo: setDispatchTo };
  return (
    <SubPage title={project} onBack={onBack} short={short}>
      <div className="flex flex-col gap-3">
        {keepers.length ? <Group sessions={keepers} {...shared} /> : <p className="px-1 text-sm text-secondary">{`还没有 ${NAMES.keeper(project)}。派活给它时会开一个。`}</p>}
        <Group title="Leader" sessions={leaders} {...shared} />
        <Group title="独行" sessions={solo} {...shared} />
      </div>
    </SubPage>
  );
}

/** A computer: what runs there. */
function MachinePage({ name, asks, onOpen, onBack, short }: { name: string; asks: AskControls; onOpen: OpenSession; onBack: () => void; short: boolean }) {
  const hub = useHub();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const machine = hub.machines.find((m) => m.name === name);
  const here = hub.sessions.filter((s) => s.machine === name && live(s)).sort(byStart);
  const shared = { asks, onOpen, dispatchTo, onDispatchTo: setDispatchTo };
  return (
    <SubPage title={name} onBack={onBack} short={short}>
      <div className="flex flex-col gap-3">
        <p className="px-1 text-xs text-secondary">
          <StateLabel tone={machine?.online ? "new" : "offline"}>{machine?.online ? "在线" : "离线"}</StateLabel>
        </p>
        {here.length === 0 ? <EmptyState title="这台电脑上没有在跑的会话" /> : null}
        <Group title="Smith" sessions={here.filter((s) => s.role === "keeper")} {...shared} />
        <Group title="Leader" sessions={here.filter((s) => s.role === "leader")} {...shared} />
        <Group title="独行" sessions={here.filter((s) => s.role === "solo")} {...shared} />
      </div>
    </SubPage>
  );
}

/** 独行: sessions without a team, by attention (docs/layout.md 11.2); the ones asking among them, with their red dot. */
function SoloPage({ asks, onOpen, onBack, short }: { asks: AskControls; onOpen: OpenSession; onBack: () => void; short: boolean }) {
  const hub = useHub();
  const solo = hub.sessions.filter((s) => s.role === "solo" && live(s)).sort(byStart);
  const groups = (["waiting", "new", "working", "quiet"] as const)
    .map((attention) => ({ attention, list: solo.filter((s) => s.attention === attention) }))
    .filter((g) => g.list.length);
  return (
    <SubPage title="独行" onBack={onBack} short={short}>
      <div className="flex flex-col gap-3">
        {groups.map((g) => (
          <section key={g.attention} aria-label={g.attention === "waiting" ? "要你回答" : ATTENTION_WORD[g.attention]} className="flex flex-col gap-2">
            {/* The ones asking need no title: their red dots say it. */}
            {g.attention === "waiting" ? null : <SectionHeader inset title={ATTENTION_WORD[g.attention]} />}
            <Card padding="none">
              <ul className="divide-y divide-border">
                {g.list.map((s) => (
                  <li key={s.id}>
                    <SoloRow session={s} asks={asks} onOpen={onOpen} />
                  </li>
                ))}
              </ul>
            </Card>
          </section>
        ))}
      </div>
    </SubPage>
  );
}

/** The page a sidebar row leads to. */
export function RoutePage({ route, asks, onOpen, onBack, short }: { route: Route; asks: AskControls; onOpen: OpenSession; onBack: () => void; short: boolean }) {
  switch (route.kind) {
    case "project":
      return <ProjectPage project={route.id} asks={asks} onOpen={onOpen} onBack={onBack} short={short} />;
    case "machine":
      return <MachinePage name={route.name} asks={asks} onOpen={onOpen} onBack={onBack} short={short} />;
    case "solo":
      return <SoloPage asks={asks} onOpen={onOpen} onBack={onBack} short={short} />;
    case "manage":
      return <ManagePage onBack={onBack} short={short} />;
  }
}
