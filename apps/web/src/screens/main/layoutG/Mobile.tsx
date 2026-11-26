import { useState } from "react";

import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { SuperAgentIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { DECK_SHORTCUT_HINT, SwipeDeck } from "@/ui/SwipeDeck";

import { SessionView } from "../../session/SessionView";
import { pageOf, repoPages } from "./model";
import { RepoHome } from "./RepoHome";
import { SuperPane } from "./SuperPane";
import { useShort, type Form } from "./useForm";

/**
 * Layout G on a phone and on an opened Fold.
 *
 * Phone: the repo pages (RepoHome); a session pushes over them, with the
 * SuperAgent one left swipe away (SwipeDeck). On the repo pages the swipe
 * turns pages instead, and the SuperAgent is the header's button (agy
 * note 1).
 *
 * Fold (19-agy F2): two halves along the hinge. The left is the repo page
 * as on the phone; the right is the session, or the SuperAgent swiped in
 * over it. With nothing chosen, the right shows the page's Keeper, and the
 * left's input steps aside so the Keeper's input is not there twice.
 */
export function Mobile({ form, initialSession }: { form: Exclude<Form, "pc">; initialSession?: string }) {
  const hub = useHub();
  const short = useShort();
  const pages = repoPages(hub);
  const [stack, setStack] = useState<string[]>(initialSession ? [initialSession] : []);
  const [current, setCurrent] = useState(() => Math.max(0, pageOf(pages, sessionById(hub, initialSession))));
  const [superOpen, setSuperOpen] = useState(false);
  const page = pages[Math.min(current, pages.length - 1)];
  const at = Math.min(current, Math.max(0, pages.length - 1));

  const top = stack.at(-1);
  const push = (id: string) => setStack((s) => (s.at(-1) === id ? s : [...s, id]));
  const pop = () => setStack((s) => s.slice(0, -1));
  const toggleSuper = () => setSuperOpen((o) => !o);
  const superButton = <IconButton icon={SuperAgentIcon} label="打开 SuperAgent" hint={DECK_SHORTCUT_HINT} onClick={() => setSuperOpen(true)} />;

  if (form === "phone") {
    const session = sessionById(hub, top);
    const main = (
      <>
        <div className={cn("h-full", top ? "hidden" : "")}>
          <RepoHome
            pages={pages}
            current={at}
            onCurrent={setCurrent}
            onOpen={push}
            onSuper={toggleSuper}
            superOpen={superOpen}
            short={short}
          />
        </div>
        {top ? (
          <SessionView
            key={top}
            sessionId={top}
            teamTab={false}
            compactControls="auto"
            onBack={() => {
              // Back to the repo the session belongs to, where the user came from.
              const index = pageOf(pages, session);
              if (stack.length === 1 && index >= 0) setCurrent(index);
              pop();
            }}
            onOpenSession={push}
            headerActions={superButton}
          />
        ) : null}
      </>
    );
    return (
      <div className="h-dvh bg-bg">
        <SwipeDeck
          mode="pager"
          open={superOpen}
          onOpenChange={setSuperOpen}
          // On the repo pages a sideways swipe turns the page; it brings the SuperAgent only from a session (agy note 1).
          disabled={!top && !superOpen}
          mainLabel={top ? "会话" : "仓库"}
          main={main}
          aside={<SuperPane fromProject={session?.project || undefined} onBack={() => setSuperOpen(false)} />}
        />
      </div>
    );
  }

  // Fold: the right half follows the chosen session, else the page's Keeper.
  const chosen = sessionById(hub, top);
  const right = chosen ?? page?.keeper;
  const rightIsPageKeeper = right !== undefined && right.id === page?.keeper?.id;
  return (
    <div className="flex h-dvh min-h-0 bg-bg">
      <div className="h-full w-1/2 min-w-0 border-r border-border">
        <RepoHome
          pages={pages}
          current={at}
          onCurrent={(index) => {
            setCurrent(index);
            // A session from another repo gives way to the new page's Keeper.
            if (chosen && pageOf(pages, chosen) !== index) setStack([]);
          }}
          selectedId={right?.id}
          onOpen={(id) => setStack([id])}
          onSuper={toggleSuper}
          superOpen={superOpen}
          showInput={!rightIsPageKeeper}
          lineInput
          short={short}
        />
      </div>
      <div className="h-full w-1/2 min-w-0">
        <SwipeDeck
          mode="pager"
          open={superOpen}
          onOpenChange={setSuperOpen}
          mainLabel="会话"
          main={
            right ? (
              <SessionView key={right.id} sessionId={right.id} teamTab={false} compactControls="auto" showConnection={false} onOpenSession={(id) => setStack([id])} />
            ) : (
              <EmptyState title="选一个 Keeper 或 Leader" detail="左边是这个仓库等你的事和它的 Leader。" />
            )
          }
          aside={<SuperPane fromProject={right?.project || undefined} onBack={() => setSuperOpen(false)} />}
        />
      </div>
    </div>
  );
}
