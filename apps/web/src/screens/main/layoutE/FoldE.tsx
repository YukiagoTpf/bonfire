import { useRef, useState } from "react";

import { useHub } from "@/model/hub";
import { keeperHome, nowSummary, sessionById, sessionName } from "@/model/selectors";
import { CountBadge } from "@/ui/CountBadge";
import { EmptyState } from "@/ui/EmptyState";
import { IconButton } from "@/ui/IconButton";
import { SwipeDeck, type SwipeDeckHandle } from "@/ui/SwipeDeck";

import { SessionView } from "../../session/SessionView";
import { AskKeeperSheet } from "../AskKeeperSheet";
import { AppBar, NoSessions, ProjectTree } from "../parts";
import { FleetTree } from "./FleetTree";
import { MachinesList, PageTitle, SoloList, SuperAgentPage, SuperButton } from "./pieces";
import { TABS, type Tab } from "./tabs";

/**
 * Layout E on a Fold's inner screen (19-agy F1): a 52 px rail (现在,
 * 项目, 电脑; the SuperAgent at its foot), a 264 px tree (等你 on top, each
 * Keeper with its Leaders under it), and the session in the rest (500 px
 * at 816). The SuperAgent takes the session's column only: a left swipe
 * there, or the rail's button; the tree stays in view.
 */
export function FoldE({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const [tab, setTab] = useState<Tab>("now");
  const [selected, setSelected] = useState<string | undefined>(initialSession);
  const [solo, setSolo] = useState(false);
  const [asking, setAsking] = useState(false);
  const [superOpen, setSuperOpen] = useState(false);
  const deck = useRef<SwipeDeckHandle>(null);
  const session = sessionById(hub, selected);
  const home = keeperHome(hub);
  const nothingAtAll = hub.sessions.every((s) => s.role === "super" || s.role === "worker" || s.ended);
  const open = (id: string) => {
    setSelected(id);
    deck.current?.close();
  };

  const column =
    tab === "now" ? (
      solo ? (
        <SoloList selectedId={selected} onOpen={open} onBack={() => setSolo(false)} backLabel="回到现在" />
      ) : (
        <div className="flex h-full min-h-0 flex-col">
          <AppBar title="现在" onAskKeeper={() => setAsking(true)} summary={nowSummary(hub)} />
          {nothingAtAll ? (
            <NoSessions onAskKeeper={() => setAsking(true)} />
          ) : (
            <div className="min-h-0 flex-1">
              <FleetTree selectedId={selected} onOpen={open} showWaiting announce onSolo={() => setSolo(true)} />
            </div>
          )}
        </div>
      )
    ) : tab === "projects" ? (
      <div className="flex h-full min-h-0 flex-col">
        <PageTitle title="项目" />
        <div className="min-h-0 flex-1 overflow-y-auto">
          <ProjectTree selectedId={selected} onOpen={open} />
        </div>
      </div>
    ) : (
      <div className="flex h-full min-h-0 flex-col">
        <PageTitle title="电脑" />
        <div className="min-h-0 flex-1 overflow-y-auto">
          <MachinesList />
        </div>
      </div>
    );

  const conversation = session ? (
    <SessionView key={session.id} sessionId={session.id} teamTab={false} compactControls="auto" showConnection={false} onOpenSession={open} />
  ) : (
    <EmptyState title="选一个 Keeper 或 Leader" detail="左边是要你定的事和各项目的队伍。往左滑是 SuperAgent。" />
  );

  return (
    <div className="flex h-dvh min-h-0 bg-bg">
      <nav aria-label="标签页" className="flex w-13 shrink-0 flex-col items-center gap-1 border-r border-border bg-surface py-2">
        {TABS.map((t) => (
          <span key={t.value} className="relative">
            <IconButton
              icon={t.icon}
              label={t.value === "now" && home.waiting.length ? `${t.label}，${home.waiting.length} 件等你` : t.label}
              variant={t.value === tab ? "secondary" : "ghost"}
              aria-current={t.value === tab ? "page" : undefined}
              onClick={() => setTab(t.value)}
            />
            {t.value === "now" && home.waiting.length ? (
              <span aria-hidden className="pointer-events-none absolute -top-1 -right-1">
                <CountBadge count={home.waiting.length} label="" />
              </span>
            ) : null}
          </span>
        ))}
        <span className="flex-1" />
        <SuperButton open={superOpen} onClick={() => deck.current?.toggle()} />
      </nav>
      <aside aria-label={TABS.find((t) => t.value === tab)?.label} className="flex w-66 shrink-0 flex-col border-r border-border bg-bg">
        {column}
      </aside>
      <main className="min-w-0 flex-1">
        <SwipeDeck
          ref={deck}
          mode="pager"
          open={superOpen}
          onOpenChange={setSuperOpen}
          disabled={asking}
          mainLabel={session ? sessionName(session) : "会话"}
          main={conversation}
          aside={<SuperAgentPage fromProject={session && session.role !== "super" ? session.project || undefined : undefined} onBack={() => deck.current?.close()} />}
        />
      </main>
      <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={open} />
    </div>
  );
}
