import { useRef, useState } from "react";

import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { EmptyState } from "@/ui/EmptyState";
import { AskKeeperIcon } from "@/ui/icons";
import { Separator } from "@/ui/Separator";
import { ShellPager, type ShellPagerHandle } from "@/ui/ShellPager";

import { LazyProjectPage } from "../../project/LazyProjectPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { SessionView } from "../../session/SessionView";
import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { treeReposOf, type Repo } from "../layoutI/model";
import { ConnectionLine, type OpenSession, type Place } from "../parts";
import { useReportPlace } from "../place";
import { useShort } from "../useForm";
import { DispatchSheet } from "./DispatchSheet";
import { FireKeeperPage, NO_FIRE_KEEPER_H } from "./FireKeeperPage";
import { EndedLeadersDisclosure, NeedYouGroup, NoSessionsH, NoSmithPageH, nothingAtAll, SoloGroup } from "./Home";
import { Layer } from "./Layer";
import { RoutePage } from "./Pages";
import { LeaderRow, ProjectTreeRow, type AskControls } from "./rows";
import { NavSidebar, type Route } from "./Sidebar";
import { FIRE_KEEPER_PAGE, HOME_PAGE, PAGE_LABELS, TopBar } from "./TopBar";
import { useAsks } from "./useAsks";
import { useScrollEdge } from "./useScrollEdge";

type FoldDetail =
  | { kind: "session"; id: string }
  | { kind: "no-smith"; projectId: string; project: string }
  | { kind: "project"; id: string; tab?: ProjectSegment; conflictNoteId?: string; sheet?: "rename" | "merge" }
  | null;

/**
 * Layout H on a Fold's inner screen (IA-1, docs/layout.md 12.3, 12.7):
 * - Same strip as phone: sidebar | Fire Keeper | Agents.
 * - Agents is a 264 px project tree on the left (project row -> Smith chat,
 *   Leaders indented underneath, 「已完成 N」 folded, 独行 at the foot) and the
 *   detail pane on the right, showing the selected session, no-Smith view, or ProjectPage.
 */
export function FoldH({ initial, onPlace }: { initial?: Place; onPlace?: (place: Place) => void }) {
  const hub = useHub();
  const short = useShort();
  const pager = useRef<ShellPagerHandle>(null);
  const startPage = initial?.page === "agents" || initial?.project ? HOME_PAGE : FIRE_KEEPER_PAGE;
  const [page, setPage] = useState(startPage);
  const [lastPage, setLastPage] = useState(startPage);
  const [route, setRoute] = useState<Route | null>(() =>
    initial?.manage || initial?.plugins || initial?.addSpaceSheet
      ? { kind: "manage", plugins: initial.plugins, addSpaceSheet: initial.addSpaceSheet }
      : null,
  );
  const [detail, setDetail] = useState<FoldDetail>(() => {
    if (initial?.project) {
      return {
        kind: "project",
        id: initial.project,
        tab: initial.projectTab,
        conflictNoteId: initial.projectConflictNoteId,
        sheet: initial.projectSheet,
      };
    }
    const given = initial?.session;
    if (given && sessionById(hub, given)?.role !== "super") return { kind: "session", id: given };
    return null;
  });
  useReportPlace(
    {
      page: lastPage === HOME_PAGE ? "agents" : "fire-keeper",
      session: detail?.kind === "session" ? detail.id : undefined,
      project: detail?.kind === "project" ? detail.id : detail?.kind === "no-smith" ? detail.projectId : undefined,
    },
    initial,
    onPlace,
  );
  const [dispatching, setDispatching] = useState(false);
  const [dispatchProject, setDispatchProject] = useState<string | undefined>();
  const [newChat, setNewChat] = useState(false);
  const asks = useAsks({ announce: true });
  const { edge, onScrollCapture } = useScrollEdge(lastPage);
  const selectedSessionId = detail?.kind === "session" ? detail.id : undefined;
  const selectedProjectId = detail?.kind === "project" ? detail.id : detail?.kind === "no-smith" ? detail.projectId : undefined;
  const session = sessionById(hub, selectedSessionId);

  const turn = (next: number) => {
    setPage(next);
    if (next >= 0) setLastPage(next);
  };
  const open = (id: string) => {
    setRoute(null);
    const target = sessionById(hub, id);
    if (target?.role === "super" && !target.ended) {
      pager.current?.go(FIRE_KEEPER_PAGE);
      return;
    }
    setDetail({ kind: "session", id });
    pager.current?.go(HOME_PAGE);
  };
  const openProjectChat = (repo: Repo) => {
    const target = repo.smith ?? repo.lastSmith;
    if (target) {
      open(target.id);
      return;
    }
    setRoute(null);
    setDetail({ kind: "no-smith", projectId: repo.projectId ?? repo.project, project: repo.project });
    pager.current?.go(HOME_PAGE);
  };
  const openProject = (projectId: string, opts?: { tab?: ProjectSegment; conflictNoteId?: string; sheet?: "rename" | "merge" }) => {
    setRoute(null);
    setDetail({ kind: "project", id: projectId, ...opts });
    pager.current?.go(HOME_PAGE);
  };
  const openDispatch = (projectId?: string) => {
    setDispatchProject(projectId);
    setDispatching(true);
  };

  const home = (
    <div className="flex h-full min-h-0">
      <aside aria-label="项目与任务" className="flex w-66 shrink-0 flex-col bg-surface-sunken">
        <ConnectionLine />
        {nothingAtAll(hub) ? (
          <NoSessionsH onDispatch={() => openDispatch()} />
        ) : (
          <FoldTree
            asks={asks}
            selectedId={selectedSessionId}
            selectedProjectId={selectedProjectId}
            onOpen={open}
            onOpenProjectChat={openProjectChat}
            onDispatch={(pid) => openDispatch(pid)}
            onSolo={() => setRoute({ kind: "solo" })}
            onOpenPlugins={() => setRoute({ kind: "manage", plugins: true })}
          />
        )}
      </aside>
      <Separator orientation="vertical" />
      <main className="flex min-w-0 flex-1 flex-col bg-bg">
        <div
          key={detail?.kind === "project" ? `p:${detail.id}` : detail?.kind === "no-smith" ? `ns:${detail.projectId}` : session ? `s:${session.id}` : "empty"}
          className="motion-fade flex min-h-0 flex-1 flex-col"
        >
          {detail?.kind === "project" ? (
            <LazyProjectPage
              key={detail.id}
              projectId={detail.id}
              mode="page"
              initialTab={detail.tab}
              initialConflictNoteId={detail.conflictNoteId}
              initialSheet={detail.sheet}
              asks={asks}
              short={short}
              onOpenSession={open}
              onOpenProject={(pid) => openProject(pid)}
              onDispatch={(pid) => openDispatch(pid)}
            />
          ) : detail?.kind === "no-smith" ? (
            <NoSmithPageH
              projectId={detail.projectId}
              projectName={detail.project}
              short={short}
              onOpenProject={(pid) => openProject(pid)}
              onStarted={open}
            />
          ) : session ? (
            <SessionView
              key={session.id}
              sessionId={session.id}
              compactControls="auto"
              showConnection={false}
              shortHeader={short}
              onOpenSession={open}
              onOpenProject={(pid) => openProject(pid)}
            />
          ) : (
            <div className="flex flex-1 items-center justify-center">
              <EmptyState icon={AskKeeperIcon} title="选一个项目或 Leader" detail="左边是各个项目和它们的 Leader，有红点的要你回答。" />
            </div>
          )}
        </div>
      </main>
    </div>
  );

  return (
    <div className="relative h-dvh bg-bg">
      <Layer hidden={Boolean(route)}>
        <div className="h-full" onScrollCapture={onScrollCapture}>
          <ShellPager
            ref={pager}
            index={page}
            onIndexChange={turn}
            disabled={Boolean(route) || dispatching}
            drawer={
              <NavSidebar
                onRoute={(next) => {
                  if (next.kind === "project") {
                    openProject(next.id, { tab: next.tab, conflictNoteId: next.conflictNoteId, sheet: next.sheet });
                    return;
                  }
                  setRoute(next);
                  turn(lastPage);
                }}
              />
            }
            header={
              <TopBar
                page={lastPage}
                short={short}
                sidebarOpen={page === -1}
                onPage={(next) => pager.current?.go(next)}
                onSidebar={() => pager.current?.go(-1)}
                onNewChat={() => setNewChat(true)}
                onDispatch={() => openDispatch()}
                homeDot={asks.anyAsks}
                edge={edge}
              />
            }
            pages={[
              {
                key: "fire-keeper",
                label: PAGE_LABELS[FIRE_KEEPER_PAGE],
                node: (
                  <FireKeeperPage
                    newChat={newChat}
                    onDismissNewChat={() => setNewChat(false)}
                    onOpen={open}
                    onOpenProject={(pid) => openProject(pid)}
                    elsewhere={{ ...NO_FIRE_KEEPER_H, go: () => pager.current?.go(HOME_PAGE) }}
                    initialStartSheet={initial?.startFireKeeperSheet}
                    initialSwapSheet={initial?.swapFireKeeperSheet}
                    onOpenPlugins={() => setRoute({ kind: "manage", plugins: true })}
                  />
                ),
              },
              { key: "home", label: PAGE_LABELS[HOME_PAGE], node: home },
            ]}
          />
        </div>
      </Layer>
      {route ? (
        <Layer over>
          <RoutePage
            route={route}
            asks={asks}
            onOpen={open}
            onOpenProject={(pid) => openProject(pid)}
            onDispatch={(pid) => openDispatch(pid)}
            onBack={() => setRoute(null)}
            short={short}
          />
        </Layer>
      ) : null}
      <DispatchSheet open={dispatching} onOpenChange={setDispatching} onOpen={open} project={dispatchProject} />
    </div>
  );
}

/** Project tree on a Fold: project row (tap = Smith chat), live Leaders indented underneath, 「已完成 N」 folded, 独行 at the foot. */
function FoldTree({
  asks,
  selectedId,
  selectedProjectId,
  onOpen,
  onOpenProjectChat,
  onDispatch,
  onSolo,
  onOpenPlugins,
}: {
  asks: AskControls;
  selectedId?: string;
  selectedProjectId?: string;
  onOpen: OpenSession;
  onOpenProjectChat: (repo: Repo) => void;
  onDispatch: (projectId?: string) => void;
  onSolo: () => void;
  onOpenPlugins?: () => void;
}) {
  const hub = useHub();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const repos = treeReposOf(hub);
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <HubPluginApprovalNotice onOpen={onOpenPlugins} />
      <div className="min-h-0 flex-1 overflow-y-auto py-2">
        <div className="flex flex-col gap-2">
          <NeedYouGroup compact selectedId={selectedId} onOpen={onOpen} />
          <ul className="flex flex-col gap-2">
          {repos.map((repo) => {
            const liveSmith = repo.smith ?? repo.smiths?.[0];
            const smithSelected = Boolean(selectedId && ((repo.smiths && repo.smiths.some((s) => s.id === selectedId)) || repo.lastSmith?.id === selectedId));
            const projectSelected = repo.projectId === selectedProjectId || smithSelected;
            const liveLeaders = repo.leaders.filter((l) => !l.ended);
            const endedLeaders = repo.leaders.filter((l) => l.ended);
            return (
              <li key={repo.key} className="flex flex-col gap-0.5">
                <ProjectTreeRow
                  repo={repo}
                  asks={asks}
                  selected={projectSelected}
                  dispatching={Boolean(liveSmith && dispatchTo === liveSmith.id)}
                  onDispatch={(on) => {
                    if (liveSmith) setDispatchTo(on ? liveSmith.id : null);
                    else onDispatch(repo.projectId ?? repo.project);
                  }}
                  onOpenProjectChat={onOpenProjectChat}
                  onOpenSession={onOpen}
                  compact
                />
                {liveLeaders.length > 0 ? (
                  <ul aria-label={`${repo.project} 的 Leader`} className="flex flex-col gap-0.5">
                    {liveLeaders.map((l) => (
                      <li key={l.id}>
                        <LeaderRow leader={l} asks={asks} onOpen={onOpen} selected={l.id === selectedId} depth={1} parts={["doing", "time"]} />
                      </li>
                    ))}
                  </ul>
                ) : null}
                <EndedLeadersDisclosure leaders={endedLeaders} asks={asks} selectedId={selectedId} onOpen={onOpen} compact />
              </li>
            );
          })}
          </ul>
        </div>
      </div>
      {hub.sessions.some((s) => s.role === "solo" && !s.ended && s.attention !== "archived") ? (
        <>
          <Separator />
          <div className="max-h-1/2 shrink-0 overflow-y-auto py-1.5">
            <SoloGroup asks={asks} onOpen={onOpen} onSolo={onSolo} selectedId={selectedId} />
          </div>
        </>
      ) : null}
    </div>
  );
}
