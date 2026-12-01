import { useState } from "react";

import { useHub } from "@/model/hub";
import { isListed } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ATTENTION_WORD } from "@/model/words";
import { ProjectAvatar } from "@/ui/Avatar";
import { EmptyState } from "@/ui/EmptyState";
import { ComputerIcon } from "@/ui/icons";
import { ListRow } from "@/ui/ListRow";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateLabel } from "@/ui/StatusDot";

import { LazyProjectPage } from "../../project/LazyProjectPage";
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

/** A group of inset rounded rows, under a title; none when empty (5.1). */
function Group({ title, sessions, ...rest }: { title?: string; sessions: Session[]; asks: AskControls; onOpen: OpenSession; dispatchTo: string | null; onDispatchTo: (id: string | null) => void }) {
  if (sessions.length === 0) return null;
  return (
    <section aria-label={title} className="flex flex-col gap-1">
      {title ? <SectionHeader title={title} /> : null}
      <ul className="flex flex-col gap-0.5">
        {sessions.map((s) => (
          <li key={s.id}>
            <AnyRow session={s} {...rest} />
          </li>
        ))}
      </ul>
    </section>
  );
}

/** A computer: its projects (clickable to project page, §12.7) and what runs there. */
function MachinePage({
  name,
  asks,
  onOpen,
  onOpenProject,
  onBack,
  short,
}: {
  name: string;
  asks: AskControls;
  onOpen: OpenSession;
  onOpenProject?: (projectId: string) => void;
  onBack: () => void;
  short: boolean;
}) {
  const hub = useHub();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const machine = hub.machines.find((m) => m.name === name);
  const here = hub.sessions.filter((s) => s.machine === name && live(s)).sort(byStart);
  const projectsHere = hub.projects.filter((p) => p.machines.includes(name));
  const shared = { asks, onOpen, dispatchTo, onDispatchTo: setDispatchTo };
  return (
    <SubPage title={name} onBack={onBack} short={short}>
      <div className="-mx-1 flex flex-col gap-2">
        <p className="px-4 text-xs text-secondary">
          <StateLabel tone={machine?.online ? "new" : "offline"}>{machine?.online ? "在线" : "离线"}</StateLabel>
        </p>
        {projectsHere.length > 0 && onOpenProject ? (
          <section aria-label="项目" className="flex flex-col gap-1">
            <SectionHeader title="项目" />
            <ul className="flex flex-col gap-0.5">
              {projectsHere.map((p) => {
                const dir = p.locations.find((l) => l.machineName === name)?.dir;
                return (
                  <li key={p.id}>
                    <ListRow
                      avatar={<ProjectAvatar project={p.name} projectId={p.id} repoAvatar={p.repoAvatar} size="sm" />}
                      title={p.name}
                      subtitle={dir ? <span className="font-mono text-tertiary">{dir}</span> : undefined}
                      chevron
                      label={`打开项目 ${p.name}`}
                      onOpen={() => onOpenProject(p.id)}
                    />
                  </li>
                );
              })}
            </ul>
          </section>
        ) : null}
        {here.length === 0 ? <EmptyState icon={ComputerIcon} title="这台电脑上没有在跑的会话" /> : null}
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
      <div className="-mx-1 flex flex-col gap-2">
        {groups.map((g) => (
          <section key={g.attention} aria-label={g.attention === "waiting" ? "要你回答" : ATTENTION_WORD[g.attention]} className="flex flex-col gap-1">
            {/* The ones asking need no title: their red dots say it. */}
            {g.attention === "waiting" ? null : <SectionHeader title={ATTENTION_WORD[g.attention]} />}
            <ul className="flex flex-col gap-0.5">
              {g.list.map((s) => (
                <li key={s.id}>
                  <SoloRow session={s} asks={asks} onOpen={onOpen} />
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </SubPage>
  );
}

/** The page a sidebar row leads to. */
export function RoutePage({
  route,
  asks,
  onOpen,
  onOpenProject,
  onDispatch,
  onBack,
  short,
}: {
  route: Route;
  asks: AskControls;
  onOpen: OpenSession;
  onOpenProject?: (projectId: string) => void;
  onDispatch?: (projectId: string) => void;
  onBack: () => void;
  short: boolean;
}) {
  const key =
    route.kind === "project" ? `p:${route.id}` : route.kind === "machine" ? `m:${route.name}` : route.kind;
  let body;
  switch (route.kind) {
    case "project":
      body = (
        <LazyProjectPage
          key={route.id}
          projectId={route.id}
          mode="page"
          initialTab={route.tab}
          initialConflictNoteId={route.conflictNoteId}
          initialSheet={route.sheet}
          asks={asks}
          onBack={onBack}
          short={short}
          onOpenSession={onOpen}
          onOpenProject={onOpenProject}
          onDispatch={onDispatch}
        />
      );
      break;
    case "machine":
      body = <MachinePage name={route.name} asks={asks} onOpen={onOpen} onOpenProject={onOpenProject} onBack={onBack} short={short} />;
      break;
    case "solo":
      body = <SoloPage asks={asks} onOpen={onOpen} onBack={onBack} short={short} />;
      break;
    case "manage":
      body = <ManagePage onBack={onBack} short={short} initialPlugins={route.plugins} initialAddSpace={route.addSpaceSheet} />;
      break;
  }
  return (
    <div key={key} className="h-full min-h-0 motion-fade">
      {body}
    </div>
  );
}
