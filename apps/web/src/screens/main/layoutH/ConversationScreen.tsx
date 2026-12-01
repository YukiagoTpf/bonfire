import { useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { NAMES } from "@/model/names";
import { projectById, sessionById, sessionProjectKey, taskOfSession, workersOf } from "@/model/selectors";
import { failureText, putBack } from "@/model/transport";
import type { SessionView as Session } from "@/model/types";
import { useSpaceDraft } from "@/spaces";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { BackIcon, ForwardIcon, InspectorIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";
import { Tabs } from "@/ui/Tabs";

import { LazyProjectPage } from "../../project/LazyProjectPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { SessionView } from "../../session/SessionView";
import { WorkerPane } from "../../session/WorkerPane";
import { Changes, editsOf, LeaderChecklist } from "../layoutI/Inspector";
import { sessionState } from "../layoutI/model";
import { STATE_WORDS, StateMark } from "../layoutI/StateMark";
import type { OpenSession } from "../parts";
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
 *   (Leader 清单/改动, Smith 账本/任务/改动, Solo 改动), and Leader
 *   Workers sheet -> pushed read-only `WorkerPane`.
 */
export function ConversationScreen({
  sessionId,
  backLabel,
  asks,
  scrollToQuestion,
  safeTop = false,
  safeBottom = false,
  onBack,
  onOpenSession,
  onOpenWorker,
  onOpenProject,
  onDispatch,
}: {
  sessionId: string;
  backLabel?: string;
  asks?: AskControls;
  scrollToQuestion?: number;
  safeTop?: boolean;
  safeBottom?: boolean;
  onBack?: () => void;
  onOpenSession: OpenSession;
  onOpenWorker: (workerId: string) => void;
  onOpenProject: (projectId: string, tab?: ProjectSegment) => void;
  onDispatch?: (projectId: string) => void;
}) {
  const hub = useHub();
  const session = sessionById(hub, sessionId);
  const [workersOpen, setWorkersOpen] = useState(false);
  const [inspectorOpen, setInspectorOpen] = useState(false);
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
      />
    );
  }

  const isLeader = session.role === "leader";
  const isKeeper = session.role === "keeper";
  const workers = isLeader ? workersOf(hub, session.id) : [];
  const projectKey = sessionProjectKey(hub, session);
  const project = projectKey ? projectById(hub, projectKey) : undefined;
  const edits = isLeader || session.role === "solo" ? editsOf(hub, session) : [];
  const task = isLeader ? taskOfSession(hub, session) : undefined;

  const canInspect = isLeader || (isKeeper && Boolean(projectKey && project)) || (session.role === "solo" && edits.length > 0);
  const inspectorLabel = isLeader ? "清单与改动" : isKeeper ? "账本与任务" : "改动";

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
        onOpenWorker={onOpenWorker}
        onOpenProject={(id) => onOpenProject(id)}
        showProjectButton={!canInspect}
        teamTab={false}
        compactControls="auto"
        safeTop={safeTop}
        safeBottom={safeBottom}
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
                      subtitle={workerSubtitle(hub, w)}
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
        title={isKeeper && project ? project.name : isLeader ? nameOf(session) : "改动"}
      >
        {isLeader ? (
          <div className="flex flex-col gap-4">
            <Tabs value={leaderTab} onChange={setLeaderTab} items={resolvedLeaderTabs} label="清单与改动" />
            {leaderTab === "checklist" ? <LeaderChecklist session={session} /> : <Changes session={session} edits={edits} />}
          </div>
        ) : isKeeper && projectKey ? (
          <LazyProjectPage
            key={`${projectKey}:${smithTab}`}
            projectId={projectKey}
            mode="tab"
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
            onDispatch={
              onDispatch
                ? (id) => {
                    setInspectorOpen(false);
                    onDispatch(id);
                  }
                : undefined
            }
          />
        ) : (
          <Changes session={session} edits={edits} />
        )}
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
}: {
  workerId: string;
  backLabel?: string;
  safeTop?: boolean;
  safeBottom?: boolean;
  onBack: () => void;
  onOpenLeader?: () => void;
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
      safeTop={safeTop}
      safeBottom={safeBottom}
    />
  );
}

/** A project that has computers and locations, with no Smith yet: dispatch starts it. */
export function NoSmithScreen({
  repo,
  backLabel = "Bonfire",
  safeTop = false,
  onBack,
  onStarted,
}: {
  repo: { key: string; project: string; projectId?: string; machine: string };
  backLabel?: string;
  safeTop?: boolean;
  onBack: () => void;
  onStarted: (sessionId: string) => void;
}) {
  const transport = useTransport();
  const [draft, setDraft] = useSpaceDraft(`nosmith:${repo.key}`);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const { edge, onScrollCapture } = useScrollEdgeKey(`nosmith:${repo.key}`);
  const name = NAMES.keeper(repo.project);
  const targetProject = repo.projectId ?? repo.project;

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
          <button
            type="button"
            aria-label={`回到列表（${backLabel}）`}
            onClick={onBack}
            className="flex h-ctl-sm max-w-36 shrink-0 cursor-pointer items-center gap-1 rounded-md pr-2 pl-1 text-sm text-secondary outline-none select-none hover:bg-hover hover:text-text active:bg-selected focus-visible:outline-2 focus-visible:outline-focus"
          >
            <BackIcon aria-hidden className="size-4 shrink-0" />
            <span className="truncate">{backLabel}</span>
          </button>
          <ProjectAvatar project={repo.project} projectId={repo.projectId} size="sm" />
          <div className="flex min-w-0 flex-1 flex-col">
            <h1 className="truncate text-base font-medium text-text">{name}</h1>
            <p className="truncate text-xs text-secondary">{repo.machine}</p>
          </div>
        </div>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-8" onScrollCapture={onScrollCapture}>
        <div className="mx-auto flex w-full max-w-chat flex-col gap-4">
          <p className="text-sm text-secondary">{`这个项目还没有 ${NAMES.keeperWord}。写一条派给它，现在就启动。`}</p>
          <LineInput
            value={draft}
            onChange={setDraft}
            busy={busy}
            focusOnMount
            placeholder={`派活给 ${name}`}
            sendLabel={`发给 ${name}`}
            onSend={(text) => {
              setBusy(true);
              setError(null);
              transport
                .askKeeper(targetProject, text)
                .then((opened) => {
                  setDraft("");
                  if (opened) onStarted(opened);
                })
                .catch((e: unknown) => {
                  if (putBack(e)) setDraft(text);
                  setError(failureText("没派出去", e));
                })
                .finally(() => setBusy(false));
            }}
          />
          {error ? <Notice tone="error">{error}</Notice> : null}
        </div>
      </div>
    </div>
  );
}
