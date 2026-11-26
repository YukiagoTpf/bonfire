import { useRef } from "react";

import { useWide } from "@/app/useWide";
import { useHub } from "@/model/hub";
import { leaderStatus } from "@/model/leaderStatus";
import { sessionName } from "@/model/selectors";
import { EmptyState } from "@/ui/EmptyState";
import { SuperAgentIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { SectionHeader } from "@/ui/SectionHeader";
import { DECK_SHORTCUT_HINT, SwipeDeck, type SwipeDeckHandle } from "@/ui/SwipeDeck";

import { LeaderStatusLine } from "../cards/LeaderStatusLine";
import { SessionView } from "../session/SessionView";

/**
 * Stands in for layouts E, F and G while they are built: their name, the
 * shared pieces they start from (SwipeDeck with the SuperAgent to the
 * right, LeaderStatusLine, the compact pills), and nothing else. Each
 * layout replaces it in its own file.
 */
export function LayoutPlaceholder({ title, sessionId }: { title: string; sessionId?: string }) {
  const hub = useHub();
  const desktop = useWide(1024);
  const deck = useRef<SwipeDeckHandle>(null);
  const superId = hub.sessions.find((s) => s.role === "super")?.id;
  const leaders = hub.sessions.filter((s) => s.role === "leader" && !s.ended);
  const openSuper = <IconButton icon={SuperAgentIcon} label="打开 SuperAgent" hint={DECK_SHORTCUT_HINT} onClick={() => deck.current?.toggle()} />;

  const main = (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header className="flex min-h-14 items-center gap-2 border-b border-border bg-surface py-1.5 pr-2 pl-4">
        <h1 className="min-w-0 flex-1 truncate text-base font-medium text-text">{title}</h1>
        {openSuper}
      </header>
      {sessionId ? (
        <div className="min-h-0 flex-1">
          <SessionView sessionId={sessionId} teamTab={false} compactControls="auto" />
        </div>
      ) : (
        <div className="min-h-0 flex-1 overflow-y-auto pb-4">
          <SectionHeader title="Leader" count={leaders.length} />
          <ul className="flex flex-col">
            {leaders.map((s) => (
              <li key={s.id} className="flex min-w-0 flex-col gap-0.5 px-4 py-2">
                <p className="truncate text-sm text-text">{sessionName(s)}</p>
                <LeaderStatusLine status={leaderStatus(s, hub.now)} />
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );

  return (
    <div className="h-dvh">
      <SwipeDeck
        ref={deck}
        mode={desktop ? "drawer" : "pager"}
        mainLabel={title}
        main={main}
        aside={superId ? <SessionView sessionId={superId} showConnection={false} compactControls="auto" /> : <EmptyState title="没有 SuperAgent" />}
      />
    </div>
  );
}
