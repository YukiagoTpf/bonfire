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
import { asking, useAsks } from "./useAsks";
import { useScrollEdge } from "./useScrollEdge";

/**
 * Layout H on a phone and a Fold's cover (docs/layout.md 12.3): one strip,
 * sidebar | Fire Keeper | home, opening on the Fire Keeper. A left swipe
 * there goes home, a right swipe brings the sidebar in; from home a right
 * swipe comes back. The bar's switch and buttons do the same. A session,
 * or a page from the sidebar, is pushed over the strip, which stays as it
 * was underneath (scroll, drafts); the system's own edge swipe takes it
 * back. Short windows (680 px high or less) get 48 px headers.
 */
export function PhoneH({ initial, onPlace }: { initial?: Place; onPlace?: (place: Place) => void }) {
  const hub = useHub();
  const short = useShort();
  const pager = useRef<ShellPagerHandle>(null);
  // On the phone a session covers the strip, so one given opens only on the Agents side; the Fire Keeper lives on its page, not in the stack.
  const startPage = initial?.page === "agents" ? HOME_PAGE : FIRE_KEEPER_PAGE;
  const given = initial?.page === "agents" && sessionById(hub, initial.session)?.role !== "super" ? initial.session : undefined;
  const [page, setPage] = useState(startPage);
  const [route, setRoute] = useState<Route | null>(null);
  const [sessionId, setSessionId] = useState(given);
  const [dispatching, setDispatching] = useState(false);
  const [newChat, setNewChat] = useState(false);
  // The page under the sidebar: where the bar stays while the sidebar is in.
  const [lastPage, setLastPage] = useState(startPage);
  useReportPlace({ page: lastPage === HOME_PAGE || sessionId ? "agents" : "fire-keeper", session: sessionId }, initial, onPlace);
  const turn = (next: number) => {
    setPage(next);
    if (next >= 0) setLastPage(next);
  };
  const asks = useAsks({ announce: true });
  const { edge, onScrollCapture } = useScrollEdge(lastPage);
  const session = sessionById(hub, sessionId);
  const pushed = Boolean(route) || Boolean(session);

  const open = (id: string) => {
    if (sessionById(hub, id)?.role === "super") {
      setSessionId(undefined);
      setRoute(null);
      pager.current?.go(FIRE_KEEPER_PAGE);
    } else setSessionId(id);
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
          onDispatch={() => setDispatching(true)}
          homeDot={asking(hub).length > 0}
          edge={edge}
        />
      }
      pages={[
        { key: "fire-keeper", label: PAGE_LABELS[FIRE_KEEPER_PAGE], node: <FireKeeperPage newChat={newChat} onDismissNewChat={() => setNewChat(false)} onOpen={open} elsewhere={{ ...NO_FIRE_KEEPER_H, go: () => pager.current?.go(HOME_PAGE) }} /> },
        {
          key: "home",
          label: PAGE_LABELS[HOME_PAGE],
          node: <PhoneHome asks={asks} onOpen={open} onSolo={() => setRoute({ kind: "solo" })} onDispatch={() => setDispatching(true)} />,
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
          <RoutePage route={route} asks={asks} onOpen={open} onBack={() => setRoute(null)} short={short} />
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
          />
        </Layer>
      ) : null}
      <DispatchSheet open={dispatching} onOpenChange={setDispatching} onOpen={open} />
    </div>
  );
}
