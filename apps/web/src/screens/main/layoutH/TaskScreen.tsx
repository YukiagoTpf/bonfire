import { useMemo, useState } from "react";

import { sessionHasBackgroundTasks } from "@/model/backgroundTasks";
import { useHub, useTransport } from "@/model/hub";
import { projectById, sessionById, sessionProjectKey } from "@/model/selectors";
import {
  isSessionBusy,
  pendingInteractionsOf,
  taskCapabilities,
  taskSessionTitle,
  type TaskEntry,
  type TaskWorkerEntry,
} from "@/model/tasks";
import { hasUserTrouble } from "@/model/trouble";
import type { SessionView as Session, TurnView } from "@/model/types";
import { StatusMark, type StatusMarkState } from "@/ui/agent";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { EmptyState } from "@/ui/EmptyState";
import {
  AddIcon,
  BackIcon,
  ChangesIcon,
  CompleteIcon,
  ComputerIcon,
  EndSessionIcon,
  InspectorIcon,
  MoreIcon,
  TerminalIcon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem, MenuSeparator } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";
import { Tabs } from "@/ui/Tabs";

import type { ProjectSegment } from "../../project/ProjectPage";
import { BackgroundTaskHistory } from "../../session/BackgroundHistory";
import { useSessionMenuActions } from "../../session/SessionActions";
import { SessionView } from "../../session/SessionView";
import { useTerminalActions } from "../../terminal/TerminalOverlay";
import { Changes, editsOf, LeaderChecklist } from "../layoutI/Inspector";
import type { OpenSession } from "../parts";
import {
  CompletedWorkersFold,
  OriginPromptBubble,
  PhoneWorkerCard,
  WaitingForWorkersLine,
  WorkerCountPill,
} from "./PhoneWorkerCard";
import "./safeArea.css";
import { AgentCircle } from "./SwipeableTaskRow";
import { WorkerSheet } from "./WorkerSheet";

type LeaderInspectorTab = "checklist" | "diff";

function leaderTabState(
  hub: ReturnType<typeof useHub>,
  session: Session,
  workers: readonly TaskWorkerEntry[],
): StatusMarkState {
  const detail = hub.details[session.id];
  const lastTurnFailed = Boolean(
    detail?.turns.at(-1)?.blocks.some((b) => b.kind === "notice" && b.tone === "error"),
  );
  if (lastTurnFailed || workers.some((w) => w.state === "error")) return "error";
  if (
    pendingInteractionsOf(hub, session.id).length > 0 ||
    hasUserTrouble(hub, session) ||
    session.attention === "waiting" ||
    workers.some((w) => w.state === "needs")
  ) {
    return "needs";
  }
  if (isSessionBusy(session) || workers.some((w) => w.state === "working")) return "working";
  if (session.attention === "new") return "unread";
  return "idle";
}

function machineLabelForTask(
  hub: ReturnType<typeof useHub>,
  task: TaskEntry | undefined,
  leader: Session | undefined,
): string {
  if (task?.machineId) {
    const matched = hub.machines.find((m) => m.id === task.machineId);
    if (matched?.name) return matched.name;
    const env = hub.envs.find((e) => e.machineId === task.machineId && e.machineName);
    if (env?.machineName) return env.machineName;
  }
  return leader?.machine || task?.machineId || "";
}

/**
 * Mobile / Fold Task screen (docs/layout.md 13.5, 14.2; design-system 7.2):
 * - 56 px top bar: back, task title + 「<ComputerIcon> machine · project」, Worker count pill
 *   (hidden when 0), and 「⋯」 menu (新建 Leader, 新建 Worker, 检视, 改动, 终端, 在 <电脑> 上打开, 完成任务).
 * - Segmented Leader tabs under the header when the task has more than one Leader.
 * - Shared SessionView transcript with inline Worker cards, Keeper origin bubble,
 *   「在等 Worker」 footer, pinned card zone, and mobile composer (「跟 Leader 说…」).
 * - Bottom-sheet Worker list → full-height Worker conversation (scoped inside the right
 *   task pane when `containedSheets` is true on Fold / iPad).
 */
export function TaskScreen({
  task,
  initialLeaderId,
  initialWorkerId,
  openSeq = 0,
  backLabel,
  safeTop = false,
  safeBottom = false,
  containedSheets = false,
  canFinish = false,
  onBack,
  onOpenSession,
  onReplaceSession,
  onOpenProject,
  onAddLeader,
  onAddWorker,
  onFinishTask,
  onFinishSession,
}: {
  task?: TaskEntry;
  initialLeaderId?: string;
  initialWorkerId?: string;
  /** Increment to open a specific Leader or Worker on an already-mounted TaskScreen. */
  openSeq?: number;
  backLabel?: string;
  safeTop?: boolean;
  safeBottom?: boolean;
  /** Mount WorkerSheet inside this task pane (Fold / iPad split view, layout 14.6). */
  containedSheets?: boolean;
  canFinish?: boolean;
  onBack?: () => void;
  onOpenSession: OpenSession;
  onReplaceSession?: OpenSession;
  onOpenProject: (projectId: string, tab?: ProjectSegment) => void;
  onAddLeader?: (task: TaskEntry) => void;
  onAddWorker?: (task: TaskEntry, parentLeaderId?: string) => void;
  onFinishTask?: (task: TaskEntry) => void;
  onFinishSession?: (sessionId: string, title: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const caps = taskCapabilities(hub);

  const leaderIds = useMemo(() => {
    if (!task) return [];
    return task.leaderIds.length > 0 ? task.leaderIds : task.allLeaderIds;
  }, [task]);

  const [selectedLeaderId, setSelectedLeaderId] = useState<string | undefined>(() => {
    if (initialWorkerId && task) {
      const w = task.workers.find((item) => item.id === initialWorkerId);
      if (w?.parentLeaderId) return w.parentLeaderId;
    }
    return initialLeaderId ?? leaderIds[0];
  });
  const [workersOpen, setWorkersOpen] = useState(() => Boolean(initialWorkerId));
  const [openWorkerId, setOpenWorkerId] = useState<string | null>(() => initialWorkerId ?? null);
  const [lastOpenSeq, setLastOpenSeq] = useState(openSeq);
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [inspectorTab, setInspectorTab] = useState<LeaderInspectorTab>("checklist");
  const [confirmEnd, setConfirmEnd] = useState(false);
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);

  if (openSeq !== lastOpenSeq) {
    setLastOpenSeq(openSeq);
    if (initialWorkerId) {
      const matchedWorker = task?.workers.find((item) => item.id === initialWorkerId);
      if (matchedWorker?.parentLeaderId) setSelectedLeaderId(matchedWorker.parentLeaderId);
      else if (initialLeaderId) setSelectedLeaderId(initialLeaderId);
      setOpenWorkerId(initialWorkerId);
      setWorkersOpen(true);
    } else if (initialLeaderId) {
      setSelectedLeaderId(initialLeaderId);
      setWorkersOpen(false);
      setOpenWorkerId(null);
    }
  }

  const activeLeaderId =
    selectedLeaderId && leaderIds.includes(selectedLeaderId) ? selectedLeaderId : leaderIds[0];
  const activeLeader = activeLeaderId ? sessionById(hub, activeLeaderId) : undefined;

  const terminal = useTerminalActions(activeLeader, (tone, text) => setNotice({ tone, text }));
  const sessionMenu = useSessionMenuActions(hub.hub, activeLeader, (next) => setNotice(next));

  const leaderSessions = useMemo(
    () =>
      leaderIds
        .map((id) => sessionById(hub, id))
        .filter((s): s is Session => Boolean(s)),
    [hub, leaderIds],
  );
  const multiLeader = leaderSessions.length > 1;
  const leaderNames = useMemo(() => {
    const names = new Map<string, string>();
    for (const id of new Set([...leaderIds, ...(task?.allLeaderIds ?? [])])) {
      const session = sessionById(hub, id);
      if (session) names.set(id, taskSessionTitle(session));
    }
    return names;
  }, [hub, leaderIds, task?.allLeaderIds]);
  const workerById = useMemo(
    () => new Map((task?.workers ?? []).map((w) => [w.id, w])),
    [task],
  );

  if (!task || !activeLeader) {
    return (
      <div data-task-screen="missing" className="flex h-full min-h-0 flex-col bg-bg">
        {onBack ? (
          <header data-safe-top={safeTop ? "" : undefined} className="shrink-0 border-b-hairline border-border bg-bg">
            <div className="flex h-14 items-center gap-2 px-2">
              <IconButton icon={BackIcon} label={backLabel ? `返回${backLabel}` : "返回"} insetFocus onClick={onBack} />
              <h1 className="min-w-0 flex-1 truncate text-base font-medium text-text">任务不在了</h1>
            </div>
          </header>
        ) : null}
        <EmptyState title="任务不在了" detail="它可能已经完成或被移除。" />
      </div>
    );
  }

  const machineName = machineLabelForTask(hub, task, activeLeader);
  const projectKey = task.projectId ?? sessionProjectKey(hub, activeLeader);
  const projectName = task.projectName ?? (projectKey ? projectById(hub, projectKey)?.name : activeLeader.project) ?? "";
  const subtitle = [machineName, projectName].filter(Boolean).join(" · ");

  const edits = editsOf(hub, activeLeader);
  const bgTasks = hub.details[activeLeader.id]?.background ?? [];
  const hasBgTasks = sessionHasBackgroundTasks(activeLeader, bgTasks);
  const todos = activeLeader.todos ?? [];
  const totalChecklist = todos.length;
  const doneChecklist = todos.filter((t) => t.status === "done").length;
  const inspectorTabs: Array<{ value: LeaderInspectorTab; label: string; count?: number }> = [
    { value: "checklist", label: totalChecklist > 0 ? `清单 ${doneChecklist}/${totalChecklist}` : "清单" },
    { value: "diff", label: "改动", ...(edits.length > 0 ? { count: edits.length } : {}) },
  ];

  const openInspector = (tab: LeaderInspectorTab = "checklist") => {
    setInspectorTab(tab);
    setInspectorOpen(true);
  };

  const openWorkerList = () => {
    setOpenWorkerId(null);
    setWorkersOpen(true);
  };

  const openWorkerConversation = (workerId: string) => {
    setOpenWorkerId(workerId);
    setWorkersOpen(true);
  };

  const activeLeaderWorkers = task.workers.filter((w) => w.parentLeaderId === activeLeader.id);
  const waitingSource = multiLeader ? activeLeaderWorkers : task.workers;
  const waitingCounts = {
    error: waitingSource.filter((w) => w.state === "error").length,
    needs: waitingSource.filter((w) => w.state === "needs").length,
    working: waitingSource.filter((w) => w.state === "working").length,
  };
  const showWaitingLine =
    !task.done &&
    !activeLeader.ended &&
    !isSessionBusy(activeLeader) &&
    (Boolean(activeLeader.waitingForWorkers) ||
      waitingCounts.error + waitingCounts.needs + waitingCounts.working > 0);

  const renderOriginPrompt = (turn: TurnView, index: number) => {
    if (index !== 0 || !task.byKeeper || turn.cause === "you" || !turn.prompt) return null;
    return (
      <OriginPromptBubble
        sender={{
          kind: "keeper",
          name: projectName ? `${projectName} Keeper` : "Keeper",
        }}
        text={turn.prompt}
        attachments={turn.attachments}
      />
    );
  };

  const renderLaunchedWorkers = (workerIds: readonly string[]) => {
    const entries = workerIds
      .map((id) => workerById.get(id))
      .filter((entry): entry is TaskWorkerEntry => Boolean(entry));
    if (entries.length === 0) return null;
    const active = entries.filter((entry) => !entry.closed);
    const closed = entries.filter((entry) => entry.closed);
    return (
      <div data-turn-workers="" className="flex flex-col gap-1.5">
        {active.map((entry) => (
          <PhoneWorkerCard
            key={entry.id}
            hub={hub}
            entry={entry}
            parentLeaderName={multiLeader ? leaderNames.get(entry.parentLeaderId) : undefined}
            onOpen={openWorkerConversation}
          />
        ))}
        <CompletedWorkersFold
          hub={hub}
          workers={closed}
          variant="inline"
          leaderNames={multiLeader ? leaderNames : undefined}
          onOpenWorker={openWorkerConversation}
        />
      </div>
    );
  };

  const showAddLeader = Boolean(caps.canAddLeader && !task.done && onAddLeader);
  const showAddWorker = Boolean(caps.canAddWorker && !task.done && onAddWorker);
  const showFinishTask = Boolean(canFinish && !task.done && onFinishTask);
  const showFinishLeader = Boolean(
    canFinish &&
      multiLeader &&
      !task.done &&
      !activeLeader.ended &&
      !activeLeader.paneUnverified &&
      onFinishSession,
  );
  const showLegacyEnd = Boolean(!canFinish && !activeLeader.ended && !activeLeader.paneUnverified);

  return (
    <div data-task-screen={task.id} className="relative flex h-full min-h-0 flex-col bg-bg">
      <header
        data-safe-top={safeTop ? "" : undefined}
        className="shrink-0 border-b-hairline border-border bg-bg"
      >
        <div className="flex h-14 items-center gap-1 px-2">
          {onBack ? (
            <IconButton
              icon={BackIcon}
              label={backLabel ? `返回${backLabel}` : "返回"}
              insetFocus
              onClick={onBack}
            />
          ) : null}
          <div className={cn("flex min-w-0 flex-1 flex-col", !onBack && "pl-2")}>
            <h1 className="truncate text-base font-medium text-text">{task.title}</h1>
            {subtitle ? (
              <p className="flex min-w-0 items-center gap-1 text-xs text-tertiary">
                <ComputerIcon aria-hidden className="size-3 shrink-0" />
                <span className="truncate">{subtitle}</span>
              </p>
            ) : null}
          </div>
          <WorkerCountPill counts={task.counts} onClick={openWorkerList} />
          <Menu
            trigger={
              <IconButton
                icon={MoreIcon}
                size="sm"
                variant="ghost"
                label={`${task.title}的更多操作`}
                noTooltip
              />
            }
          >
            {showAddLeader ? (
              <MenuItem icon={AddIcon} onSelect={() => onAddLeader?.(task)}>
                新建 Leader
              </MenuItem>
            ) : null}
            {showAddWorker ? (
              <MenuItem icon={AddIcon} onSelect={() => onAddWorker?.(task, activeLeader.id)}>
                新建 Worker
              </MenuItem>
            ) : null}
            {showAddLeader || showAddWorker ? <MenuSeparator /> : null}
            <MenuItem icon={InspectorIcon} onSelect={() => openInspector("checklist")}>
              检视
            </MenuItem>
            <MenuItem icon={ChangesIcon} onSelect={() => openInspector("diff")}>
              改动
            </MenuItem>
            {terminal.open ? (
              <MenuItem icon={TerminalIcon} onSelect={terminal.open}>
                终端
              </MenuItem>
            ) : null}
            {terminal.focus ? (
              <MenuItem icon={ComputerIcon} disabled={terminal.busy} onSelect={terminal.focus}>
                {machineName ? `在 ${machineName} 上打开` : "回到电脑"}
              </MenuItem>
            ) : null}
            {sessionMenu.hasItems ? (
              <>
                <MenuSeparator />
                {sessionMenu.items}
              </>
            ) : null}
            {showFinishLeader || showFinishTask || showLegacyEnd ? <MenuSeparator /> : null}
            {showFinishLeader ? (
              <MenuItem
                icon={CompleteIcon}
                onSelect={() => onFinishSession?.(activeLeader.id, taskSessionTitle(activeLeader))}
              >
                完成当前 Leader
              </MenuItem>
            ) : null}
            {showFinishTask ? (
              <MenuItem icon={CompleteIcon} onSelect={() => onFinishTask?.(task)}>
                完成任务
              </MenuItem>
            ) : null}
            {showLegacyEnd ? (
              <MenuItem icon={EndSessionIcon} danger onSelect={() => setConfirmEnd(true)}>
                结束会话
              </MenuItem>
            ) : null}
          </Menu>
        </div>

        {multiLeader ? (
          <div
            role="tablist"
            aria-label="Leader 切换"
            data-leader-tabs=""
            className="flex gap-1 border-t-hairline border-border bg-bg px-3 py-2"
          >
            {leaderSessions.map((leader) => {
              const selected = leader.id === activeLeader.id;
              const label = taskSessionTitle(leader);
              const mark = leaderTabState(
                hub,
                leader,
                task.workers.filter((w) => w.parentLeaderId === leader.id),
              );
              return (
                <button
                  key={leader.id}
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  data-leader-tab={leader.id}
                  onClick={() => setSelectedLeaderId(leader.id)}
                  className={cn(
                    "flex min-h-ctl-sm min-w-0 flex-1 cursor-pointer items-center justify-center gap-1.5 rounded-lg px-2 text-xs font-medium outline-none select-none transition-colors duration-fast focus-visible:ring-2 focus-visible:ring-focus/45",
                    selected
                      ? "border-hairline border-border bg-surface text-text shadow-xs"
                      : "text-secondary hover:bg-hover hover:text-text",
                  )}
                >
                  <AgentCircle agent={leader.agent} size="xs" />
                  <span className="truncate">{label}</span>
                  {mark !== "idle" ? <StatusMark state={mark} slot={false} /> : null}
                </button>
              );
            })}
          </div>
        ) : null}
      </header>

      {notice ? (
        <div className="shrink-0 px-3 pt-2">
          <Notice tone={notice.tone} onDismiss={() => setNotice(null)}>
            {notice.text}
          </Notice>
        </div>
      ) : null}

      <div className="min-h-0 flex-1">
        <SessionView
          key={activeLeader.id}
          sessionId={activeLeader.id}
          header={false}
          showTerminalStrip={false}
          teamTab={false}
          composerMode="phone"
          composerPlaceholder="跟 Leader 说…"
          showConnection
          safeBottom={safeBottom}
          hideInternalWakes
          renderOriginPrompt={renderOriginPrompt}
          renderLaunchedWorkers={renderLaunchedWorkers}
          afterTimeline={
            showWaitingLine ? (
              <WaitingForWorkersLine counts={waitingCounts} onOpenWorkers={openWorkerList} />
            ) : null
          }
          onOpenSession={onOpenSession}
          onReplaceSession={onReplaceSession ?? onOpenSession}
          onOpenWorker={openWorkerConversation}
          onOpenProject={(id) => onOpenProject(id)}
          onOpenChanges={() => openInspector("diff")}
        />
      </div>

      <WorkerSheet
        open={workersOpen}
        onOpenChange={setWorkersOpen}
        workers={task.workers}
        activeWorkerId={openWorkerId}
        onSelectWorker={setOpenWorkerId}
        multiLeader={multiLeader}
        leaderNames={leaderNames}
        machineName={machineName}
        canAddWorker={showAddWorker}
        canFinish={canFinish}
        safeBottom={safeBottom}
        contained={containedSheets}
        onAddWorker={showAddWorker ? () => onAddWorker?.(task, activeLeader.id) : undefined}
        onFinishWorker={
          canFinish && onFinishSession
            ? (worker) => {
                setWorkersOpen(false);
                setOpenWorkerId(null);
                onFinishSession(worker.id, worker.title);
              }
            : undefined
        }
        onOpenSession={onOpenSession}
        onOpenProject={(id) => onOpenProject(id)}
      />

      <Sheet open={inspectorOpen} onOpenChange={setInspectorOpen} title={task.title}>
        <div className="flex flex-col gap-4">
          <Tabs value={inspectorTab} onChange={setInspectorTab} items={inspectorTabs} label="清单与改动" />
          {inspectorTab === "checklist" ? (
            <LeaderChecklist session={activeLeader} />
          ) : (
            <Changes session={activeLeader} edits={edits} />
          )}
          {hasBgTasks ? <BackgroundTaskHistory session={activeLeader} tasks={bgTasks} inset /> : null}
        </div>
      </Sheet>

      {sessionMenu.sheet}

      <ConfirmDialog
        open={confirmEnd}
        onOpenChange={setConfirmEnd}
        title={`结束「${taskSessionTitle(activeLeader)}」？`}
        description="agent 会停下。对话记录还在，之后能恢复会话。"
        confirmLabel="结束"
        onConfirm={() => {
          void transport.endSession(activeLeader.id).catch((e: unknown) =>
            setNotice({ tone: "error", text: String(e) }),
          );
        }}
      />
    </div>
  );
}
