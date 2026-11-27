import { useRef, useState } from "react";

import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { ProjectAvatar } from "@/ui/Avatar";
import { EmptyState } from "@/ui/EmptyState";
import { ShellPager, type ShellPagerHandle } from "@/ui/ShellPager";

import { SessionView } from "../../session/SessionView";
import { ConnectionLine, type OpenSession } from "../parts";
import { fleetBranches } from "../layoutE/FleetTree";
import { useShort } from "../layoutE/useForm";
import { Layer } from "../layoutF/Phone";
import { DispatchSheet } from "./DispatchSheet";
import { FireKeeperPage } from "./FireKeeperPage";
import { NoSessionsH, nothingAtAll, SoloEntry } from "./Home";
import { RoutePage } from "./Pages";
import { LeaderRow, SmithRow, type AskControls } from "./rows";
import { NavSidebar, type Route } from "./Sidebar";
import { FIRE_KEEPER_PAGE, HOME_PAGE, PAGE_LABELS, TopBar } from "./TopBar";
import { asking, useAsks } from "./useAsks";
import { useScrollEdge } from "./useScrollEdge";

/**
 * Layout H on a Fold's inner screen (discussion 20): the same strip as
 * the phone, sidebar | Fire Keeper | home. The Fire Keeper takes the
 * whole screen; the home is layout E's Fold without its rail: a 264 px
 * tree (each Smith, its Leaders one step in, red dots on the rows that
 * ask) and the selected session in the rest. The sidebar does what the
 * rail did.
 */
export function FoldH({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const short = useShort();
  const pager = useRef<ShellPagerHandle>(null);
  const startsOnSuper = sessionById(hub, initialSession)?.role === "super";
  const [page, setPage] = useState(FIRE_KEEPER_PAGE);
  const [lastPage, setLastPage] = useState(FIRE_KEEPER_PAGE);
  const [route, setRoute] = useState<Route | null>(null);
  const [selected, setSelected] = useState(startsOnSuper ? undefined : initialSession);
  const [dispatching, setDispatching] = useState(false);
  const [newChat, setNewChat] = useState(false);
  const asks = useAsks({ announce: true });
  const { edge, onScrollCapture } = useScrollEdge(lastPage);
  const session = sessionById(hub, selected);
  const turn = (next: number) => {
    setPage(next);
    if (next >= 0) setLastPage(next);
  };
  const open = (id: string) => {
    setRoute(null);
    if (sessionById(hub, id)?.role === "super") {
      pager.current?.go(FIRE_KEEPER_PAGE);
      return;
    }
    setSelected(id);
    pager.current?.go(HOME_PAGE);
  };

  const home = (
    <div className="flex h-full min-h-0">
      <aside aria-label="Smith 和 Leader" className="flex w-66 shrink-0 flex-col border-r border-border bg-bg">
        <ConnectionLine />
        {nothingAtAll(hub) ? <NoSessionsH onDispatch={() => setDispatching(true)} /> : <FoldTree asks={asks} selectedId={selected} onOpen={open} onSolo={() => setRoute({ kind: "solo" })} />}
      </aside>
      <main className="min-w-0 flex-1">
        {session ? (
          <SessionView key={session.id} sessionId={session.id} teamTab={false} compactControls="auto" showConnection={false} shortHeader={short} onOpenSession={open} />
        ) : (
          <EmptyState title="选一个 Smith 或 Leader" detail="左边是各项目的 Smith 和它们的 Leader，有红点的要你回答。" />
        )}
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
              onDispatch={() => setDispatching(true)}
              homeDot={asking(hub).length > 0}
              edge={edge}
            />
          }
          pages={[
            { key: "fire-keeper", label: PAGE_LABELS[FIRE_KEEPER_PAGE], node: <FireKeeperPage newChat={newChat} onDismissNewChat={() => setNewChat(false)} onOpen={open} /> },
            { key: "home", label: PAGE_LABELS[HOME_PAGE], node: home },
          ]}
        />
        </div>
      </Layer>
      {route ? (
        <Layer over>
          <RoutePage route={route} asks={asks} onOpen={open} onBack={() => setRoute(null)} short={short} />
        </Layer>
      ) : null}
      <DispatchSheet open={dispatching} onOpenChange={setDispatching} onOpen={open} />
    </div>
  );
}

/** Each project's Smith with its Leaders one step in (layout E's tree, without 等你 on top); 独行 in one row at the foot. */
function FoldTree({ asks, selectedId, onOpen, onSolo }: { asks: AskControls; selectedId?: string; onOpen: OpenSession; onSolo: () => void }) {
  const hub = useHub();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 overflow-y-auto pb-3">
        <ul className="flex flex-col divide-y divide-border">
          {fleetBranches(hub).map((b) => (
            <li key={b.project}>
              {b.keepers.map(({ keeper, leaders }) => (
                <div key={keeper.id}>
                  <SmithRow
                    keeper={keeper}
                    asks={asks}
                    onOpen={onOpen}
                    selected={keeper.id === selectedId}
                    dispatching={dispatchTo === keeper.id}
                    onDispatch={(on) => setDispatchTo(on ? keeper.id : null)}
                    compact
                  />
                  <ul aria-label={`${keeper.project} 的 Leader`}>
                    {leaders.map((l) => (
                      <li key={l.id}>
                        <LeaderRow leader={l} asks={asks} onOpen={onOpen} selected={l.id === selectedId} depth={1} parts={["doing", "time"]} />
                      </li>
                    ))}
                  </ul>
                </div>
              ))}
              {b.orphans.length ? (
                <div>
                  <div className="flex min-h-8 items-center gap-2 px-4 pt-2">
                    <ProjectAvatar project={b.project} size="xs" />
                    <span className="truncate text-xs text-secondary">{b.project}</span>
                  </div>
                  <ul aria-label={`${b.project} 的 Leader`}>
                    {b.orphans.map((l) => (
                      <li key={l.id}>
                        <LeaderRow leader={l} asks={asks} onOpen={onOpen} selected={l.id === selectedId} depth={1} parts={["doing", "time"]} />
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}
            </li>
          ))}
        </ul>
      </div>
      {hub.sessions.some((s) => s.role === "solo" && !s.ended && s.attention !== "archived") ? (
        <div className="shrink-0 border-t border-border p-2">
          <SoloEntry onSolo={onSolo} />
        </div>
      ) : null}
    </div>
  );
}
