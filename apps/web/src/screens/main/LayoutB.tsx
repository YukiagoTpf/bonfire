import { useState } from "react";

import { useWide } from "@/app/useWide";
import { useHub } from "@/model/hub";
import { projectCounts, projectKeepers, projectSolo, sessionById } from "@/model/selectors";
import { ProjectAvatar } from "@/ui/Avatar";
import { EmptyState } from "@/ui/EmptyState";
import { BackIcon, CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateCounts } from "@/ui/StateCounts";

import { SessionView } from "../session/SessionView";
import { AskKeeperSheet } from "./AskKeeperSheet";
import { AppBar, AskKeeperBox, KeeperRow, LedgerView, SessionRow, TaskList } from "./parts";

/**
 * B: project home. Projects on the left; in the middle the chosen
 * project's page: 「跟 Keeper 说」 on top, its tasks (with state) and its
 * ledger (流水, 沉淀) below. A session opens in a split on the right.
 *
 * 1280 px and up: three columns. 768–1279: projects and home; an open
 * session takes the home's place, with a way back. Narrower: one page at a
 * time, projects → home → session.
 */
export function LayoutB({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const wide = useWide(768);
  const veryWide = useWide(1280);
  const initialProject = sessionById(hub, initialSession)?.project ?? hub.projects[0]?.id;
  const [project, setProject] = useState<string | undefined>(wide ? initialProject : initialSession ? initialProject : undefined);
  const [selected, setSelected] = useState<string | undefined>(initialSession);
  const [asking, setAsking] = useState(false);
  const session = sessionById(hub, selected);

  const projectList = (
    <aside aria-label="项目" className="flex h-full min-h-0 w-full min-w-0 flex-col border-r border-border bg-surface md:w-64 md:shrink-0">
      <AppBar onAskKeeper={() => setAsking(true)} />
      <SectionHeader title="项目" count={hub.projects.length} />
      <ul className="min-h-0 flex-1 overflow-y-auto pb-4">
        {hub.projects.map((p) => {
          const counts = projectCounts(hub, p.id);
          return (
            <li key={p.id}>
              <ListRow
                avatar={<ProjectAvatar project={p.name} />}
                title={p.name}
                subtitle={`${p.machines.join("、")} · ${counts.total} 个会话`}
                selected={p.id === project}
                label={`项目 ${p.name}`}
                onOpen={() => {
                  setProject(p.id);
                  setSelected(undefined);
                }}
                meta={<StateCounts waiting={counts.waiting} working={counts.working} fresh={counts.fresh} />}
              />
            </li>
          );
        })}
      </ul>
    </aside>
  );

  const home = project ? (
    <ProjectHome
      project={project}
      selectedId={selected}
      onOpen={setSelected}
      onBack={wide ? undefined : () => setProject(undefined)}
    />
  ) : (
    <EmptyState title="还没有项目" detail="在电脑上开一个会话，它的目录就是一个项目。" />
  );

  const sessionPane = session ? (
    <SessionView
      key={session.id}
      sessionId={session.id}
      showConnection={!wide}
      onOpenSession={setSelected}
      onBack={veryWide ? undefined : () => setSelected(undefined)}
      headerActions={veryWide ? <IconButton icon={CloseIcon} label="关掉右边的会话" onClick={() => setSelected(undefined)} /> : undefined}
    />
  ) : null;

  if (!wide) {
    return (
      <div className="h-dvh bg-bg">
        {sessionPane ?? (project ? home : projectList)}
        <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={setSelected} />
      </div>
    );
  }
  return (
    <div className="flex h-dvh min-h-0 bg-bg">
      <div className="flex">{projectList}</div>
      {veryWide || !session ? <main className="min-w-0 flex-1 overflow-y-auto">{home}</main> : null}
      {session ? <section aria-label="会话" className={veryWide ? "w-xl shrink-0 border-l border-border" : "min-w-0 flex-1"}>{sessionPane}</section> : null}
      <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={setSelected} />
    </div>
  );
}

function ProjectHome({
  project,
  selectedId,
  onOpen,
  onBack,
}: {
  project: string;
  selectedId?: string;
  onOpen: (id: string) => void;
  onBack?: () => void;
}) {
  const hub = useHub();
  const info = hub.projects.find((p) => p.id === project);
  const keepers = projectKeepers(hub, project);
  const solo = projectSolo(hub, project).filter((s) => !s.ended);
  if (!info) return null;
  return (
    // oxlint-disable-next-line bonfire/spacing-scale -- 40 px under the list: off the 2.4 scale; moving it changes the layout, so it waits for a decision
    <div className="mx-auto flex max-w-3xl flex-col gap-2 pb-10">
      <header className="flex items-center gap-3 px-4 pt-4 pb-2">
        {onBack ? <IconButton icon={BackIcon} label="回到项目列表" onClick={onBack} /> : null}
        <ProjectAvatar project={info.name} size="lg" />
        <div className="flex min-w-0 flex-1 flex-col">
          <h1 className="truncate text-lg font-medium text-text">{info.name}</h1>
          <span className="truncate font-mono text-xs text-secondary">
            {info.machines.join("、")} · {info.dirs[0]}
          </span>
        </div>
      </header>
      <div className="px-4">
        <AskKeeperBox project={project} onOpen={onOpen} />
      </div>
      {keepers.length ? (
        <ul>
          {keepers.map((k) => (
            <li key={k.id}>
              <KeeperRow keeper={k} selected={k.id === selectedId} onOpen={onOpen} />
            </li>
          ))}
        </ul>
      ) : null}
      <SectionHeader title="任务" />
      <TaskList project={project} selectedId={selectedId} onOpen={onOpen} />
      {solo.length ? (
        <>
          <SectionHeader title="独行" count={solo.length} />
          <ul>
            {solo.map((s) => (
              <li key={s.id}>
                <SessionRow session={s} selected={s.id === selectedId} onOpen={onOpen} omitProject />
              </li>
            ))}
          </ul>
        </>
      ) : null}
      <SectionHeader title="账本" />
      <LedgerView projectIds={[project]} />
    </div>
  );
}
