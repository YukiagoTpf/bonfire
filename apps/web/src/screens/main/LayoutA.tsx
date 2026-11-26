import { useState } from "react";

import { useWide } from "@/app/useWide";
import { useHub } from "@/model/hub";
import { sessionById, taskById } from "@/model/selectors";
import { EmptyState } from "@/ui/EmptyState";
import { InspectorIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";

import { SessionView } from "../session/SessionView";
import { AskKeeperSheet } from "./AskKeeperSheet";
import { AppBar, NoSessions, NowSections, ProjectTree, TaskPanel } from "./parts";

/**
 * A: sidebar + session. The sidebar has 「现在」 (等你, 新进展, 工作中) on
 * top and the project tree below; the session in the middle; on the right
 * a panel for the task (goal, acceptance and evidence, changes, background
 * tasks) that folds away.
 *
 * 1024 px and up: three columns. 768–1023: sidebar and session, the panel
 * is a sheet. Narrower: the sidebar is the page, a session covers it.
 */
export function LayoutA({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const wide = useWide(768);
  const veryWide = useWide(1024);
  const [selected, setSelected] = useState<string | undefined>(initialSession);
  const [panelOpen, setPanelOpen] = useState(true);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [asking, setAsking] = useState(false);
  const session = sessionById(hub, selected);
  const task = taskById(hub, session?.taskId);

  const togglePanel = session?.taskId ? (
    <IconButton
      icon={InspectorIcon}
      label={veryWide && panelOpen ? "收起任务面板" : "打开任务面板"}
      onClick={() => (veryWide ? setPanelOpen((v) => !v) : setSheetOpen(true))}
    />
  ) : null;

  const sidebar = (
    <aside aria-label="现在和项目" className="flex h-full min-h-0 w-full min-w-0 flex-col border-r border-border bg-surface md:w-80 md:shrink-0">
      <AppBar onAskKeeper={() => setAsking(true)} />
      <nav className="min-h-0 flex-1 overflow-y-auto pb-6">
        <NowSections selectedId={selected} onOpen={setSelected} />
        <SectionHeader title="项目" count={hub.projects.length} />
        <ProjectTree selectedId={selected} onOpen={setSelected} />
      </nav>
    </aside>
  );

  const main = session ? (
    <SessionView
      key={session.id}
      sessionId={session.id}
      showConnection={!wide}
      onBack={wide ? undefined : () => setSelected(undefined)}
      onOpenSession={setSelected}
      headerActions={togglePanel}
    />
  ) : hub.sessions.length === 0 ? (
    <NoSessions onAskKeeper={() => setAsking(true)} />
  ) : (
    <EmptyState title="选一个会话" detail="左边是要你看的事和各个项目。" />
  );

  return (
    <div className="flex h-dvh min-h-0 bg-bg">
      {wide || !session ? <div className={wide ? "flex" : "flex w-full"}>{sidebar}</div> : null}
      {wide || session ? <main className="min-w-0 flex-1">{main}</main> : null}
      {veryWide && session?.taskId && panelOpen ? (
        <aside aria-label="任务" className="w-80 shrink-0 overflow-y-auto border-l border-border bg-surface">
          <TaskPanel task={task} />
        </aside>
      ) : null}
      <Sheet open={sheetOpen && !veryWide} onOpenChange={setSheetOpen} title="任务">
        <TaskPanel task={task} />
      </Sheet>
      <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={setSelected} />
    </div>
  );
}
