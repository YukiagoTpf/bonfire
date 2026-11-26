import { useRef, useState } from "react";

import { useHub } from "@/model/hub";
import { keeperHome, nowSummary, sessionById, sessionName } from "@/model/selectors";
import { AddIcon, AskKeeperIcon, CloseIcon, NowIcon, PinIcon, TerminalIcon, UnpinIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem } from "@/ui/Menu";
import { DECK_SHORTCUT_HINT, SwipeDeck, type SwipeDeckHandle } from "@/ui/SwipeDeck";

import { SessionView } from "../../session/SessionView";
import { AskKeeperSheet } from "../AskKeeperSheet";
import { ConnectionLine } from "../parts";
import { FleetTree, TreeRow } from "./FleetTree";
import { Inspector } from "./Inspector";
import { Overview } from "./Overview";
import { SoloList, SuperAgentPage, SuperButton } from "./pieces";

type View = "home" | "solo" | "session";

/**
 * Layout E on a desktop (19-agy P1). The fleet tree stays on the left,
 * 240 px. Home is the 「态势台」 (Overview). A Keeper or a Leader opens
 * three columns: tree, the session (820 px at 1440), and the inspector
 * (380). The SuperAgent is a 420 px drawer from the right, ⌘J or the top
 * bar's button; pinned, it sits beside the page instead of over it.
 * 等你 is listed once a page (0.4): the band at home, the tree otherwise.
 */
export function PcE({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const [selected, setSelected] = useState<string | undefined>(initialSession);
  const [view, setView] = useState<View>(initialSession ? "session" : "home");
  const [asking, setAsking] = useState(false);
  const [superOpen, setSuperOpen] = useState(false);
  const [pinned, setPinned] = useState(false);
  const deck = useRef<SwipeDeckHandle>(null);
  const session = view === "session" ? sessionById(hub, selected) : undefined;
  const waiting = keeperHome(hub).waiting.length;
  const open = (id: string) => {
    setSelected(id);
    setView("session");
  };

  const top = (
    <TreeRow selected={view === "home"} label={`态势总览${waiting ? `，${waiting} 件等你` : ""}`} onOpen={() => setView("home")}>
      <NowIcon className="size-4 shrink-0 text-secondary" />
      <span className="min-w-0 flex-1 truncate text-sm text-text">态势总览</span>
      {waiting ? <span className="shrink-0 text-xs text-waiting-text tabular-nums">{waiting} 件等你</span> : null}
    </TreeRow>
  );

  const body =
    view === "home" ? (
      <Overview onOpen={open} onSolo={() => setView("solo")} onAskKeeper={() => setAsking(true)} />
    ) : view === "solo" ? (
      <div className="mx-auto h-full max-w-3xl">
        <SoloList selectedId={selected} onOpen={open} onBack={() => setView("home")} backLabel="回到态势总览" />
      </div>
    ) : session ? (
      <div className="flex h-full min-h-0">
        <div className="min-w-0 flex-1">
          <SessionView key={session.id} sessionId={session.id} teamTab={false} showConnection={false} onOpenSession={open} />
        </div>
        <Inspector key={session.id} session={session} onOpen={open} />
      </div>
    ) : (
      <Overview onOpen={open} onSolo={() => setView("solo")} onAskKeeper={() => setAsking(true)} />
    );

  const shell = (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header className="flex h-11 shrink-0 items-center gap-3 border-b border-border bg-surface pr-2 pl-4">
        <span className="shrink-0 text-sm font-medium text-text">Bonfire</span>
        <span className="min-w-0 flex-1 truncate text-xs text-secondary">{nowSummary(hub)}</span>
        <Menu trigger={<IconButton icon={AddIcon} label="新建会话或跟 Keeper 说" noTooltip />}>
          <MenuItem icon={AskKeeperIcon} onSelect={() => setAsking(true)}>
            跟 Keeper 说
          </MenuItem>
          <MenuItem icon={TerminalIcon}>自己开一个会话</MenuItem>
        </Menu>
        <SuperButton open={superOpen} onClick={() => deck.current?.toggle()} />
      </header>
      <ConnectionLine />
      <div className="flex min-h-0 flex-1">
        <nav aria-label="舰队" className="flex w-60 shrink-0 flex-col border-r border-border bg-bg pt-1">
          <FleetTree selectedId={view === "session" ? selected : undefined} onOpen={open} showWaiting={view !== "home"} announce onSolo={() => setView("solo")} top={top} />
        </nav>
        <main className="min-w-0 flex-1">{body}</main>
      </div>
    </div>
  );

  return (
    <div className="h-dvh bg-bg">
      <SwipeDeck
        ref={deck}
        mode="drawer"
        pinned={pinned}
        open={superOpen}
        onOpenChange={setSuperOpen}
        mainLabel={session ? sessionName(session) : "态势总览"}
        main={shell}
        aside={
          <SuperAgentPage
            fromProject={session && session.role !== "super" ? session.project || undefined : undefined}
            headerActions={
              <>
                <IconButton
                  icon={pinned ? UnpinIcon : PinIcon}
                  label={pinned ? "取消钉住 SuperAgent" : "把 SuperAgent 钉在旁边"}
                  aria-pressed={pinned}
                  onClick={() => setPinned((v) => !v)}
                />
                <IconButton icon={CloseIcon} label="收起 SuperAgent" hint={DECK_SHORTCUT_HINT} onClick={() => deck.current?.close()} />
              </>
            }
          />
        }
      />
      <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={open} />
    </div>
  );
}
