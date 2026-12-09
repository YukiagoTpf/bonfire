import { useState } from "react";

import { sessionHasBackgroundTasks } from "@/model/backgroundTasks";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { projectById, projectKeepers, sessionById, sessionProjectKey, taskOfSession, workersOf } from "@/model/selectors";
import { hasParentToldTrouble, hasUserTrouble } from "@/model/trouble";
import type { WorktreeResultView } from "@/model/transport";
import type { SessionView as Session } from "@/model/types";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { BackButton } from "@/ui/BackButton";
import { BackIcon, ForwardIcon, InspectorIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Sheet } from "@/ui/Sheet";
import { Tabs } from "@/ui/Tabs";

import { LazyProjectPage } from "../../project/LazyProjectPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { BackgroundTaskHistory } from "../../session/BackgroundHistory";
import { SessionView } from "../../session/SessionView";
import { ParentToldNote, TroubleText } from "../../session/TroubleNotice";
import { WorkerPane } from "../../session/WorkerPane";
import { Changes, editsOf, LeaderChecklist } from "../layoutI/Inspector";
import { sessionState } from "../layoutI/model";
import { STATE_WORDS, StateMark } from "../layoutI/StateMark";
import type { OpenSession } from "../parts";
import NewSessionForm from "../NewSessionForm";
import { NoSmith, StartSmithComposer } from "../StartSmithComposer";
import { nameOf } from "./names";
import "./safeArea.css";
import type { AskControls } from "./rows";
import { useScrollEdgeKey } from "./useScrollEdge";

type LeaderTab = "checklist" | "diff";

function workerSummaryText(hub: ReturnType<typeof useHub>, workers: Session[]): { state: ReturnType<typeof sessionState>; label: string } {
  const asking = workers.filter((w) => {
    const st = sessionState(hub, w, true);
    return st === "asks";
  });
  if (asking.length > 0) {
    return { state: "asks", label: `Worker ${asking.length} 个在问：${nameOf(asking[0]!)}` };
  }
  const running = workers.filter((w) => !w.ended && sessionState(hub, w, true) === "working");
  if (running.length > 0) {
    return { state: "working", label: `Worker ${running.length} 个在跑：${nameOf(running[0]!)}` };
  }
  const errored = workers.filter((w) => sessionState(hub, w, true) === "error");
  if (errored.length > 0) {
    return { state: "error", label: `Worker ${errored.length} 个出错：${nameOf(errored[0]!)}` };
  }
  return { state: "idle", label: `${workers.length} 个 Worker` };
}

function workerSubtitle(hub: ReturnType<typeof useHub>, worker: Session): string {
  const state = sessionState(hub, worker, true);
  const word = STATE_WORDS[state];
  const line = worker.brief?.ask ?? worker.brief?.now ?? worker.brief?.outcome;
  return line ? `${word} · ${line}` : word;
}

/**
 * Top tappable Workers bar inside a Leader conversation (Phone & Fold):
 * one line summarizing Workers (`Worker 1 个在跑：… ›`), opening a bottom Sheet
 * whose rows push read-only Worker screens.
 */
function LeaderWorkersBar({
  workers,
  onOpenSheet,
}: {
  workers: Session[];
  onOpenSheet: () => void;
}) {
  const hub = useHub();
  const { state, label } = workerSummaryText(hub, workers);
  return (
    <div className="shrink-0 px-4 pt-2 pb-1 sm:px-6">
      <div className="mx-auto w-full max-w-chat">
        <button
          type="button"
          onClick={onOpenSheet}
          aria-label={`${label}，共 ${workers.length} 个 Worker`}
          className="flex min-h-11 w-full cursor-pointer items-center gap-2 rounded-lg bg-surface-sunken px-3 text-left text-sm text-text outline-none select-none hover:bg-hover active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
        >
          <StateMark state={state} />
          <span className="min-w-0 flex-1 truncate">{label}</span>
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

  const isLeader = session.role === "leader";
  const isKeeper = session.role === "keeper";
  const workers = isLeader ? workersOf(hub, session.id) : [];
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
  const inspectorLabel = isLeader
    ? "清单与改动"
    : isKeeper && projectKey && project
      ? "账本与任务"
      : edits.length > 0
        ? "改动"
        : "检视";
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
        onBack={onBack}
        backLabel={backLabel}
        onOpenSession={onOpenSession}
        onReplaceSession={onReplaceSession ?? onOpenSession}
        onOpenWorker={onOpenWorker}
        onOpenProject={(id) => onOpenProject(id)}
        showProjectButton={!canInspect}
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
        headerActions={
          canInspect ? (
            <IconButton
              icon={InspectorIcon}
              size="sm"
              variant="ghost"
              label={inspectorLabel}
              onClick={() => openInspector()}
            />
          ) : null
        }
        onOpenChanges={() => openInspector("diff")}
      />

      {isLeader && workers.length > 0 ? (
        <Sheet open={workersOpen} onOpenChange={setWorkersOpen} title="Worker">
          <div className="rounded-lg bg-surface-sunken py-1">
            <ul aria-label="Worker" className="flex flex-col gap-0.5">
              {workers.map((w) => {
                const wState = sessionState(hub, w, true);
                return (
                  <li key={w.id}>
                    <ListRow
                      look="inset"
                      avatar={
                        <SessionAvatar
                          project={w.project}
                          projectId={w.projectId}
                          agent={w.agent}
                          model={w.model}
                          emoji={w.emoji}
                          repoAvatar={w.repoAvatar}
                        />
                      }
                      title={nameOf(w)}
                      subtitle={
                        hasUserTrouble(hub, w) && w.trouble ? (
                          <span className="text-waiting-text">
                            <TroubleText trouble={w.trouble} />
                          </span>
                        ) : hasParentToldTrouble(hub, w) ? (
                          <span className="truncate">
                            工作中 · <ParentToldNote session={w} />
                          </span>
                        ) : (
                          workerSubtitle(hub, w)
                        )
                      }
                      meta={<StateMark state={wState} />}
                      chevron
                      label={`${nameOf(w)}，${STATE_WORDS[wState]}`}
                      onOpen={() => {
                        setWorkersOpen(false);
                        onOpenWorker(w.id);
                      }}
                    />
                  </li>
                );
              })}
            </ul>
          </div>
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
