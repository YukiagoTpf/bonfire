import { useRef, useState } from "react";

import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { ShellPager, type ShellPagerHandle } from "@/ui/ShellPager";

import { SessionView } from "../../session/SessionView";
import { Inspector } from "../layoutE/Inspector";
import { Layer } from "../layoutF/Phone";
import { DispatchSheet } from "./DispatchSheet";
import { FireKeeperPage } from "./FireKeeperPage";
import { PcBoard } from "./PcBoard";
import { PcSidebar } from "./Sidebar";
import { FIRE_KEEPER_PAGE, HOME_PAGE, PAGE_LABELS, TopBar } from "./TopBar";
import { asking, useAsks } from "./useAsks";
import { useScrollEdge } from "./useScrollEdge";

/**
 * Layout H on a desktop (discussion 20): layout F's 184 px sidebar stays
 * on the left (the Fire Keeper, the home by project, computers); the rest
 * is two pages side by side, 「Fire Keeper | Agents」, switched from the bar,
 * with ⌘J, or with a two-finger swipe on a trackpad. It opens on the Fire
 * Keeper. The home is the Smith cards and the Leader monitor; a Smith or
 * a Leader opens on the home page as its session and the inspector (队伍与
 * 任务 / 改动 / 账本), the board kept underneath as it was.
 */
export function PcH({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const pager = useRef<ShellPagerHandle>(null);
  const given = sessionById(hub, initialSession);
  const [page, setPage] = useState(given && given.role !== "super" ? HOME_PAGE : FIRE_KEEPER_PAGE);
  const [openId, setOpenId] = useState(given && given.role !== "super" ? given.id : undefined);
  const [filter, setFilter] = useState<string | null>(null);
  const [dispatching, setDispatching] = useState(false);
  const [newChat, setNewChat] = useState(false);
  const asks = useAsks({ announce: true });
  const { edge, onScrollCapture } = useScrollEdge(page);
  const session = sessionById(hub, openId);

  const open = (id: string) => {
    if (sessionById(hub, id)?.role === "super") {
      pager.current?.go(FIRE_KEEPER_PAGE);
      return;
    }
    setOpenId(id);
    pager.current?.go(HOME_PAGE);
  };

  const home = (
    <div className="relative h-full min-h-0">
      <Layer hidden={Boolean(session)}>
        <PcBoard asks={asks} filter={filter} onOpen={open} onDispatch={() => setDispatching(true)} />
      </Layer>
      {session ? (
        <Layer over>
          <div className="flex h-full min-h-0">
            <div className="min-w-0 flex-1">
              <SessionView key={session.id} sessionId={session.id} teamTab={false} onBack={() => setOpenId(undefined)} onOpenSession={open} />
            </div>
            <Inspector key={session.id} session={session} onOpen={open} />
          </div>
        </Layer>
      ) : null}
    </div>
  );

  return (
    <div className="flex h-dvh min-h-0 bg-bg">
      <PcSidebar
        page={page}
        filter={filter}
        onFireKeeper={() => pager.current?.go(FIRE_KEEPER_PAGE)}
        onFilter={(project) => {
          setFilter(project);
          setOpenId(undefined);
          pager.current?.go(HOME_PAGE);
        }}
      />
      <div className="min-w-0 flex-1" onScrollCapture={onScrollCapture}>
        <ShellPager
          ref={pager}
          index={page}
          onIndexChange={setPage}
          gestures="wheel"
          shortcut
          disabled={dispatching}
          header={
            <TopBar
              page={page}
              short={false}
              onPage={(next) => {
                // Agents again from a session: back to the board.
                if (next === HOME_PAGE && page === HOME_PAGE) setOpenId(undefined);
                pager.current?.go(next);
              }}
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
      <DispatchSheet open={dispatching} onOpenChange={setDispatching} onOpen={open} project={filter ?? undefined} />
    </div>
  );
}
