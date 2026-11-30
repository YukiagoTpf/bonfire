import { useRef, useState } from "react";

import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { ShellPager, type ShellPagerHandle } from "@/ui/ShellPager";

import { SessionView } from "../../session/SessionView";
import type { Place } from "../parts";
import { useReportPlace } from "../place";
import { useShort } from "../useForm";
import { DispatchSheet } from "./DispatchSheet";
import { FireKeeperPage, NO_FIRE_KEEPER_H } from "./FireKeeperPage";
import { PhoneHome } from "./Home";
import { Layer } from "./Layer";
import { RoutePage } from "./Pages";
import { NavSidebar, type Route } from "./Sidebar";
import { FIRE_KEEPER_PAGE, HOME_PAGE, PAGE_LABELS, TopBar } from "./TopBar";
import { useAsks } from "./useAsks";
import { useScrollEdge } from "./useScrollEdge";

/**
 * Layout H on a phone and a Fold's cover (docs/layout.md 12.3, 12.7): one strip,
 * sidebar | Fire Keeper | home, opening on the Fire Keeper. A session,
 * or a page from the sidebar / project entry, is pushed over the strip, which
 * stays as it was underneath (scroll, drafts). Short windows (680 px high or less)
 * get 48 px headers.
 */
export function PhoneH({ initial, onPlace }: { initial?: Place; onPlace?: (place: Place) => void }) {
  const hub = useHub();
  const short = useShort();
  const pager = useRef<ShellPagerHandle>(null);
  const startPage = initial?.page === "agents" || initial?.project ? HOME_PAGE : FIRE_KEEPER_PAGE;
  const given = initial?.page === "agents" && sessionById(hub, initial.session)?.role !== "super" ? initial.session : undefined;
  const [page, setPage] = useState(startPage);
  const [route, setRoute] = useState<Route | null>(() => {
    if (initial?.manage || initial?.plugins || initial?.addSpaceSheet) {
      return { kind: "manage", plugins: initial.plugins, addSpaceSheet: initial.addSpaceSheet };
    }
    if (initial?.project) {
      return {
        kind: "project",
        id: initial.project,
        tab: initial.projectTab,
        conflictNoteId: initial.projectConflictNoteId,
        sheet: initial.projectSheet,
      };
    }
    return null;
  });
  const [sessionId, setSessionId] = useState(given);
  const [dispatching, setDispatching] = useState(false);
  const [dispatchProject, setDispatchProject] = useState<string | undefined>();
  const [newChat, setNewChat] = useState(false);
  // The page under the sidebar: where the bar stays while the sidebar is in.
  const [lastPage, setLastPage] = useState(startPage);
  useReportPlace(
    {
      page: lastPage === HOME_PAGE || sessionId || route?.kind === "project" ? "agents" : "fire-keeper",
      session: sessionId,
      project: route?.kind === "project" ? route.id : undefined,
    },
    initial,
    onPlace,
  );
  const turn = (next: number) => {
    setPage(next);
    if (next >= 0) setLastPage(next);
  };
  const asks = useAsks({ announce: true });
  const { edge, onScrollCapture } = useScrollEdge(lastPage);
  const session = sessionById(hub, sessionId);
  const pushed = Boolean(route) || Boolean(session);

  const open = (id: string) => {
    const target = sessionById(hub, id);
    if (target?.role === "super" && !target.ended) {
      setSessionId(undefined);
      setRoute(null);
      pager.current?.go(FIRE_KEEPER_PAGE);
    } else {
      setSessionId(id);
    }
  };
  const openProject = (projectId: string) => {
    setSessionId(undefined);
    setRoute({ kind: "project", id: projectId });
  };
  const openDispatch = (projectId?: string) => {
    setDispatchProject(projectId);
    setDispatching(true);
  };

  const shell = (
    <ShellPager
      ref={pager}
      index={page}
      onIndexChange={turn}
      disabled={pushed || dispatching}
      drawer={
        <NavSidebar
          onRoute={(next) => {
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
              onOpenProject={openProject}
              elsewhere={{ ...NO_FIRE_KEEPER_H, go: () => pager.current?.go(HOME_PAGE) }}
              initialStartSheet={initial?.startFireKeeperSheet}
              initialSwapSheet={initial?.swapFireKeeperSheet}
              onOpenPlugins={() => setRoute({ kind: "manage", plugins: true })}
            />
          ),
        },
        {
          key: "home",
          label: PAGE_LABELS[HOME_PAGE],
          node: <PhoneHome asks={asks} onOpen={open} onOpenProject={openProject} onSolo={() => setRoute({ kind: "solo" })} onDispatch={() => openDispatch()} onOpenPlugins={() => setRoute({ kind: "manage", plugins: true })} />,
        },
      ]}
    />
  );

  return (
    <div className="relative h-dvh bg-bg">
      <Layer hidden={pushed}>
        <div className="h-full" onScrollCapture={onScrollCapture}>
          {shell}
        </div>
      </Layer>
      {route ? (
        <Layer over hidden={Boolean(session)}>
          <RoutePage
            route={route}
            asks={asks}
            onOpen={open}
            onOpenProject={openProject}
            onDispatch={(pid) => openDispatch(pid)}
            onBack={() => setRoute(null)}
            short={short}
          />
        </Layer>
      ) : null}
      {session ? (
        <Layer over>
          <SessionView
            key={session.id}
            sessionId={session.id}
            teamTab={false}
            compactControls="auto"
            shortHeader={short}
            onBack={() => setSessionId(undefined)}
            onOpenSession={open}
            onOpenProject={openProject}
          />
        </Layer>
      ) : null}
      <DispatchSheet open={dispatching} onOpenChange={setDispatching} onOpen={open} project={dispatchProject} />
    </div>
  );
}
