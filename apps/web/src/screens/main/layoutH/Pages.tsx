import { homeSessions } from "@/model/boards";
import { useHub } from "@/model/hub";
import { isListed } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ATTENTION_WORD } from "@/model/words";
import { SectionHeader } from "@/ui/SectionHeader";

import type { PluginsInitial } from "../../plugins/PluginsPage";
import { LazyProjectPage } from "../../project/LazyProjectPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { MachinePage } from "../MachinePage";
import { ManagePage, SubPage } from "../ManagePage";
import type { OpenSession } from "../parts";
import { SoloRow, type AskControls } from "./rows";

/** Secondary pages pushed onto Phone or shown in Fold right pane. */
export type Route =
  | { kind: "project"; id: string; tab?: ProjectSegment; conflictNoteId?: string; sheet?: "rename" | "merge" }
  | { kind: "machine"; name: string }
  | { kind: "solo" }
  | { kind: "manage"; plugins?: PluginsInitial | true; addSpaceSheet?: boolean };

const live = (s: Session) => isListed(s) && s.role !== "worker" && s.role !== "super";
const byStart = (a: Session, b: Session) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);

/** 独行: sessions without a team, by attention (docs/layout.md 11.2); the ones asking among them, with their red dot. */
export function SoloPage({
  asks,
  onOpen,
  onBack,
  backLabel,
  short,
}: {
  asks: AskControls;
  onOpen: OpenSession;
  onBack: () => void;
  backLabel?: string;
  short: boolean;
}) {
  const hub = useHub();
  const solo = homeSessions(hub).filter((s) => s.role === "solo" && live(s)).sort(byStart);
  const groups = (["waiting", "new", "working", "quiet"] as const)
    .map((attention) => ({ attention, list: solo.filter((s) => s.attention === attention) }))
    .filter((g) => g.list.length);
  return (
    <SubPage title="独行" onBack={onBack} backLabel={backLabel} scrollKey="solo" short={short}>
      <div className="flex flex-col gap-4">
        {groups.map((g) => (
          <section key={g.attention} aria-label={g.attention === "waiting" ? "要你回答" : ATTENTION_WORD[g.attention]} className="flex flex-col gap-1.5">
            {/* The ones asking need no title: their red dots say it. */}
            {g.attention === "waiting" ? null : <SectionHeader title={ATTENTION_WORD[g.attention]} inset />}
            <div className="rounded-lg bg-surface-sunken py-1">
              <ul className="flex flex-col gap-0.5">
                {g.list.map((s) => (
                  <li key={s.id}>
                    <SoloRow session={s} asks={asks} look="inset" onOpen={onOpen} />
                  </li>
                ))}
              </ul>
            </div>
          </section>
        ))}
      </div>
    </SubPage>
  );
}

/** The page a navigation entry leads to. */
export function RoutePage({
  route,
  asks,
  onOpen,
  onOpenProject,
  onOpenBoard,
  onDispatch,
  onOpenMachine,
  onBack,
  backLabel,
  short,
}: {
  route: Route;
  asks: AskControls;
  onOpen: OpenSession;
  onOpenProject?: (projectId: string) => void;
  onOpenBoard?: (boardId: string) => void;
  onDispatch?: (projectId: string) => void;
  onOpenMachine?: (name: string) => void;
  onBack: () => void;
  backLabel?: string;
  short: boolean;
}) {
  const key = route.kind === "project" ? `p:${route.id}` : route.kind === "machine" ? `m:${route.name}` : route.kind;
  let body;
  switch (route.kind) {
    case "project":
      body = (
        <LazyProjectPage
          key={route.id}
          projectId={route.id}
          mode="page"
          initialTab={route.tab}
          initialConflictNoteId={route.conflictNoteId}
          initialSheet={route.sheet}
          asks={asks}
          onBack={onBack}
          short={short}
          onOpenSession={onOpen}
          onOpenProject={onOpenProject}
          onOpenBoard={onOpenBoard}
          onDispatch={onDispatch}
        />
      );
      break;
    case "machine":
      body = <MachinePage name={route.name} asks={asks} onOpen={onOpen} onOpenProject={onOpenProject} onOpenBoard={onOpenBoard} onBack={onBack} backLabel={backLabel} short={short} />;
      break;
    case "solo":
      body = <SoloPage asks={asks} onOpen={onOpen} onBack={onBack} backLabel={backLabel} short={short} />;
      break;
    case "manage":
      body = (
        <ManagePage
          onBack={onBack}
          backLabel={backLabel}
          short={short}
          initialPlugins={route.plugins}
          initialAddSpace={route.addSpaceSheet}
          onOpenMachine={onOpenMachine}
        />
      );
      break;
  }
  return (
    <div key={key} className="h-full min-h-0 motion-fade">
      {body}
    </div>
  );
}
