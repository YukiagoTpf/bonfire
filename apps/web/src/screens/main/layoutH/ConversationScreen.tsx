import { useMemo, useState } from "react";

import { sessionHasBackgroundTasks } from "@/model/backgroundTasks";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { projectById, projectKeepers, sessionById, sessionProjectKey, taskOfSession, workersOf } from "@/model/selectors";
import { hasParentToldTrouble, hasUserTrouble } from "@/model/trouble";
import type { WorktreeResultView } from "@/model/transport";
import type { SessionView as Session } from "@/model/types";
import { Activity, StatusMark, TeamTree, type TeamTreeNode } from "@/ui/agent";
import { ProjectAvatar } from "@/ui/Avatar";
import { BackButton } from "@/ui/BackButton";
import { BackIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Sheet } from "@/ui/Sheet";
import { Tabs } from "@/ui/Tabs";

import { LazyProjectPage } from "../../project/LazyProjectPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { BackgroundTaskHistory } from "../../session/BackgroundHistory";
import { SessionView } from "../../session/SessionView";
import { buildLeaderTeamTree, buildTeamActivity, summarizeWorkersSubbar } from "../../session/teamActivity";
import { ParentToldNote, TroubleText } from "../../session/TroubleNotice";
import { WorkerPane, WorkerTakenOverBar } from "../../session/WorkerPane";
import { Changes, editsOf, LeaderChecklist } from "../layoutI/Inspector";
import type { OpenSession } from "../parts";
import NewSessionForm from "../NewSessionForm";
import { NoSmith, StartSmithComposer } from "../StartSmithComposer";
import { nameOf } from "./names";
import "./safeArea.css";
import type { AskControls } from "./rows";
import { useScrollEdgeKey } from "./useScrollEdge";

type LeaderTab = "checklist" | "diff";

/**
 * Single tappable Workers sub-bar inside a Leader conversation (design-system 7.2):
 * 「2 个 Worker 在跑 · 1 个等你 ›」, opening the Worker sheet (TeamTree + Activity).
 */
function LeaderWorkersBar({
  workers,
  onOpenSheet,
}: {
  workers: Session[];
  onOpenSheet: () => void;
}) {
  const hub = useHub();
  const { label, mark, total } = summarizeWorkersSubbar(hub, workers);
  return (
    <div data-workers-subbar="" className="shrink-0 border-b-hairline border-border bg-bg px-4 py-1.5 sm:px-6">
      <div className="mx-auto w-full max-w-chat">
        <button
          type="button"
          onClick={onOpenSheet}
          aria-label={`${label}，共 ${total} 个 Worker`}
          className="flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-full border-hairline border-border bg-surface px-3 text-left text-sm text-secondary shadow-xs outline-none select-none press hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        >
          <StatusMark state={mark} />
          <span className="min-w-0 flex-1 truncate tabular-nums">{label}</span>
          <ForwardIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
        </button>
      </div>
    </div>
  );
}

/**
 * Conversation screen for Phone (pushed) and Fold right pane:
 * - Renders `SessionView` with compact nav bar, bottom-sheet Inspector
 *   (Leader 清单/改动, Keeper 账本/任务/改动, Solo 改动), and Leader
 *   Workers sheet -> pushed read-only `WorkerPane`.
 */
export function ConversationScreen({
  sessionId,
  backLabel,
  asks,
  scrollToQuestion,
  safeTop = false,
  safeBottom = false,
  defaultContextOpen = false,
  defaultHeadlessMoveOpen = false,
  defaultWorktreeDeleteConfirm,
  composerStopping,
  onBack,
  onOpenSession,
  onReplaceSession,
  onOpenWorker,
  onOpenProject,
  onOpenStart,
  onProjectRemoved,
  onDispatch,
  onSmithStarted,
}: {
  sessionId: string;
  backLabel?: string;
  asks?: AskControls;
  scrollToQuestion?: number;
  safeTop?: boolean;
  safeBottom?: boolean;
  defaultContextOpen?: boolean;
  defaultHeadlessMoveOpen?: boolean;
  defaultWorktreeDeleteConfirm?: WorktreeResultView;
  composerStopping?: boolean;
  onBack?: () => void;
  onOpenSession: OpenSession;
  onReplaceSession?: OpenSession;
  onOpenWorker: (workerId: string) => void;
  onOpenProject: (projectId: string, tab?: ProjectSegment) => void;
  onOpenStart?: (projectId: string) => void;
  onProjectRemoved?: (projectId: string) => void;
  onDispatch?: (projectId: string) => void;
  onSmithStarted?: OpenSession;
}) {
  const hub = useHub();
  const transport = useTransport();
  const localMachine = useLocalMachine()?.machineId;  const session = sessionById(hub, sessionId);
  const [workersOpen, setWorkersOpen] = useState(false);
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [launchingProjectId, setLaunchingProjectId] = useState<string | null>(null);
  const [leaderTab, setLeaderTab] = useState<LeaderTab>("checklist");
  const [smithTab, setSmithTab] = useState<ProjectSegment>("log");
  const isLeader = session?.role === "leader";
  const workers = useMemo(
    () => (session && isLeader ? workersOf(hub, session.id) : []),
    [hub, isLeader, session],
  );
  // Build TeamTree + Activity only while the Worker sheet is open, including per-Worker trouble notes.
  const teamSheetData = useMemo(() => {
    if (!workersOpen || !session || !isLeader || workers.length === 0) return null;
    const base = buildLeaderTeamTree(hub, session, workers);
    const byId = new Map(workers.map((w) => [w.id, w]));
    const attachTrouble = (node: TeamTreeNode): TeamTreeNode => {
      const worker = byId.get(node.id);
      const children = node.children?.map(attachTrouble);
      if (!worker) return children ? { ...node, children } : node;
      if (hasUserTrouble(hub, worker) && worker.trouble) {
        return { ...node, detail: <TroubleText trouble={worker.trouble} />, detailTone: "waiting", children };
      }
      if (hasParentToldTrouble(hub, worker)) {
        return { ...node, detail: <>工作中 · <ParentToldNote session={worker} /></>, children };
      }
      return children ? { ...node, children } : node;
    };
    return {
      tree: { ...base, nodes: base.nodes.map(attachTrouble) },
      activity: buildTeamActivity(hub, session, workers),
    };
  }, [hub, isLeader, session, workers, workersOpen]);

  if (!session) {
    return (
      <SessionView
        sessionId={sessionId}
        onBack={onBack}
        backLabel={backLabel}
        safeTop={safeTop}
        safeBottom={safeBottom}
        defaultContextOpen={defaultContextOpen}
        composerStopping={composerStopping}
      />
    );
  }

  const isKeeper = session.role === "keeper";
  const projectKey = sessionProjectKey(hub, session);
  const project = projectKey ? projectById(hub, projectKey) : undefined;
  const startSmith = isKeeper && session.ended && projectKey && projectKeepers(hub, projectKey).length === 0 ? (
    <StartSmithComposer key={projectKey} projectId={projectKey} onStarted={onSmithStarted} />
  ) : undefined;
  const edits = isLeader || session.role === "solo" ? editsOf(hub, session) : [];
  const task = isLeader ? taskOfSession(hub, session) : undefined;
  const bgTasks = hub.details[session.id]?.background ?? [];
  const hasBgTasks = sessionHasBackgroundTasks(session, bgTasks);

  const canInspect = isLeader || (isKeeper && Boolean(projectKey && project)) || (session.role === "solo" && edits.length > 0) || hasBgTasks;
  const inspectorTitle = isKeeper && project
    ? project.name
    : isLeader
      ? nameOf(session)
      : edits.length === 0 && hasBgTasks
        ? "检视"
        : "改动";

  const openInspector = (tab?: LeaderTab | ProjectSegment) => {
    if (tab === "checklist" || tab === "diff") {
      if (isLeader) setLeaderTab(tab);
      else if (isKeeper && tab === "diff") setSmithTab("diff");
    }
    setInspectorOpen(true);
  };

  const todos = session.todos ?? [];
  const criteria = task?.acceptance.criteria ?? [];
  const totalChecklistCount = todos.length + criteria.length;
  const doneChecklistCount = todos.filter((t) => t.status === "done").length + criteria.filter((c) => c.met).length;
  const checklistCountText = totalChecklistCount > 0 ? `清单 ${doneChecklistCount}/${totalChecklistCount}` : "清单";
  const resolvedLeaderTabs: Array<{ value: LeaderTab; label: string; count?: number }> = [
    { value: "checklist", label: checklistCountText },
    { value: "diff", label: "改动", ...(edits.length > 0 ? { count: edits.length } : {}) },
  ];

  return (
    <>
      <SessionView
        key={sessionId}
        sessionId={sessionId}
        phoneChrome
        onBack={onBack}
        backLabel={backLabel}
        onOpenSession={onOpenSession}
        onReplaceSession={onReplaceSession ?? onOpenSession}
        onOpenWorker={onOpenWorker}
        onOpenProject={(id) => onOpenProject(id)}
        showProjectButton={false}
        teamTab={false}
        compactControls="auto"
        safeTop={safeTop}
        safeBottom={safeBottom}
        defaultContextOpen={defaultContextOpen}
        defaultHeadlessMoveOpen={defaultHeadlessMoveOpen}
        defaultWorktreeDeleteConfirm={defaultWorktreeDeleteConfirm}
        composerStopping={composerStopping}
        endedComposer={startSmith}
        scrollToQuestion={scrollToQuestion}
        topSlot={
          isLeader && workers.length > 0 ? (
            <LeaderWorkersBar workers={workers} onOpenSheet={() => setWorkersOpen(true)} />
          ) : null
        }
        onOpenInspector={canInspect ? () => openInspector() : undefined}
        onOpenChanges={() => openInspector("diff")}
      />

      {isLeader && workers.length > 0 ? (
        <Sheet open={workersOpen} onOpenChange={setWorkersOpen} title="团队与动态">
          {teamSheetData ? (
            <div data-workers-sheet="" className="flex flex-col gap-4">
              <section aria-label="团队树" className="flex flex-col gap-2">
                <h3 className="px-1 text-xs font-medium text-secondary">团队树</h3>
                <TeamTree
                  nodes={teamSheetData.tree.nodes}
                  completed={teamSheetData.tree.completed}
                  selectedId={session.id}
                  onSelect={(id) => {
                    if (id === session.id) return;
                    setWorkersOpen(false);
                    onOpenWorker(id);
                  }}
                />
              </section>
              <section aria-label="团队动态" className="flex flex-col gap-2">
                <h3 className="px-1 text-xs font-medium text-secondary">团队动态</h3>
                <Activity items={teamSheetData.activity} />
              </section>
            </div>
          ) : null}
        </Sheet>
      ) : null}

      <Sheet
        open={inspectorOpen}
        onOpenChange={setInspectorOpen}
        title={inspectorTitle}
      >
        <div className="flex flex-col gap-4">
          {isLeader ? (
            <>
              <Tabs value={leaderTab} onChange={setLeaderTab} items={resolvedLeaderTabs} label="清单与改动" />
              {leaderTab === "checklist" ? <LeaderChecklist session={session} /> : <Changes session={session} edits={edits} />}
            </>
          ) : isKeeper && projectKey ? (
            <LazyProjectPage
              key={`${projectKey}:${smithTab}`}
              projectId={projectKey}
              mode="tab"
              inSheet
              initialTab={smithTab}
              asks={asks}
              onOpenSession={(id) => {
                setInspectorOpen(false);
                onOpenSession(id);
              }}
              onOpenProject={(id) => {
                setInspectorOpen(false);
                onOpenProject(id);
              }}
              onRemoved={(id) => {
                setInspectorOpen(false);
                onProjectRemoved?.(id);
              }}
              onDispatch={
                onDispatch
                  ? (id) => {
                      setInspectorOpen(false);
                      onDispatch(id);
                    }
                  : undefined
              }
              onNewSession={(id) => {
                setInspectorOpen(false);
                if (onOpenStart && hub.hub.caps.runtime) {
                  onOpenStart(id);
                } else {
                  setLaunchingProjectId(id);
                }
              }}
            />
          ) : edits.length > 0 || !hasBgTasks ? (
            <Changes session={session} edits={edits} />
          ) : null}
          <BackgroundTaskHistory session={session} tasks={bgTasks} inset />
        </div>
      </Sheet>

      <Sheet
        open={launchingProjectId !== null}
        onOpenChange={(open) => {
          if (!open) setLaunchingProjectId(null);
        }}
        title="新建会话"
      >
        {launchingProjectId !== null ? (
          <NewSessionForm
            envs={hub.envs}
            machines={hub.machines}
            machineId={localMachine}
            locations={projectById(hub, launchingProjectId)?.locations}
            transport={transport}
            close={() => setLaunchingProjectId(null)}
            closeLabel="取消"
            opened={(id) => {
              setLaunchingProjectId(null);
              onOpenSession(id);
            }}
          />
        ) : null}
      </Sheet>
    </>
  );
}

/** Pushed read-only Worker screen (`‹ leaderTitle`). */
export function WorkerScreen({
  workerId,
  backLabel,
  safeTop = false,
  safeBottom = false,
  onBack,
  onOpenLeader,
  onOpenSession,
  onReplaceSession,
}: {
  workerId: string;
  backLabel?: string;
  safeTop?: boolean;
  safeBottom?: boolean;
  onBack: () => void;
  onOpenLeader?: () => void;
  onOpenSession?: OpenSession;
  onReplaceSession?: OpenSession;
}) {
  const hub = useHub();
  const worker = sessionById(hub, workerId);
  const parentLeader = worker?.parentId ? sessionById(hub, worker.parentId) : undefined;
  const resolvedBack = backLabel ?? (parentLeader ? nameOf(parentLeader) : "返回");

  if (!worker) {
    return (
      <div className="flex h-full min-h-0 flex-col bg-bg">
        <header data-safe-top={safeTop ? "" : undefined} className="shrink-0 border-b border-border bg-bg">
          <div className="flex h-11 items-center gap-2 px-2">
            <IconButton icon={BackIcon} label="返回" insetFocus onClick={onBack} />
            <h1 className="min-w-0 flex-1 truncate text-base font-medium text-text">Worker 不在了</h1>
          </div>
        </header>
        <div className="flex flex-1 items-center justify-center p-4 text-sm text-secondary">这个 Worker 已经结束了。</div>
      </div>
    );
  }

  if (worker.takenOver) {
    return (
      <SessionView
        sessionId={worker.id}
        phoneChrome
        onBack={onBack}
        backLabel={resolvedBack}
        onOpenSession={onOpenSession}
        onReplaceSession={onReplaceSession ?? onOpenSession}
        teamTab={false}
        safeTop={safeTop}
        safeBottom={safeBottom}
        topSlot={<WorkerTakenOverBar leaderName={parentLeader ? nameOf(parentLeader) : undefined} />}
      />
    );
  }

  return (
    <WorkerPane
      worker={worker}
      onBack={onBack}
      backLabel={resolvedBack}
      onOpenLeader={onOpenLeader ?? onBack}
      onOpenSession={onOpenSession}
      onReplaceSession={onReplaceSession}
      safeTop={safeTop}
      safeBottom={safeBottom}
    />
  );
}

/** A project that has never had a Keeper. */
export function NoSmithScreen({
  repo,
  backLabel = "Bonfire",
  safeTop = false,
  safeBottom = false,
  onBack,
  onStarted,
}: {
  repo: { key: string; project: string; projectId?: string; machine: string };
  backLabel?: string;
  safeTop?: boolean;
  safeBottom?: boolean;
  onBack: () => void;
  onStarted: (sessionId: string) => void;
}) {
  const { edge, onScrollCapture } = useScrollEdgeKey(`nosmith:${repo.key}`);
  const name = NAMES.keeper(repo.project);

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header
        data-safe-top={safeTop ? "" : undefined}
        className={
          edge
            ? "shrink-0 border-b border-border bg-bg transition-colors duration-fast ease-out"
            : "shrink-0 border-b border-transparent bg-bg transition-colors duration-fast ease-out"
        }
      >
        <div className="flex h-11 items-center gap-2 px-2">
          <BackButton label={backLabel} ariaLabel={`回到列表（${backLabel}）`} onClick={onBack} />
          <ProjectAvatar project={repo.project} projectId={repo.projectId} size="sm" />
          <div className="flex min-w-0 flex-1 flex-col">
            <h1 className="truncate text-base font-medium text-text">{name}</h1>
            <p className="truncate text-xs text-secondary">{repo.machine}</p>
          </div>
        </div>
      </header>
      <div className="min-h-0 flex-1" onScrollCapture={onScrollCapture}>
        <NoSmith project={repo.project} projectId={repo.projectId ?? repo.project} safeBottom={safeBottom} onStarted={onStarted} />
      </div>
    </div>
  );
}
