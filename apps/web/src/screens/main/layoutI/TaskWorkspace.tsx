import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { useHub, useTransport, useWatch } from "@/model/hub";
import { runsOnMachine, useLocalMachine } from "@/model/localMachine";
import { retryOutgoingMessage, useOutgoingMessages } from "@/model/outgoingMessages";
import { sessionEnv } from "@/model/selectors";
import { sessionActions } from "@/model/sessionActions";
import { isSessionBusy, leaderWaitingForWorkers, workerCountsOf } from "@/model/tasks";
import { ScreenUnrecognizedError, failureText, putBack } from "@/model/transport";
import { hasUserTrouble } from "@/model/trouble";
import type { HubSnapshot, SessionView as Session, TurnView } from "@/model/types";
import { useSessionDraft } from "@/model/useSessionDraft";
import { DiffCounts, MachineChip, StatusMark, type StatusMarkState } from "@/ui/agent";
import { AgentMark } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import {
  AddIcon,
  BranchIcon,
  CompleteIcon,
  ComputerIcon,
  InspectorIcon,
  MoreIcon,
  RenameIcon,
  TerminalIcon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { Tooltip } from "@/ui/Tooltip";

import { EarlierTurns, ScrollToBottomButton, useSessionScroll } from "../../session/EarlierTurns";
import { HeadlessMoveNotice, MovedFromLine, useHeadlessMoveController } from "../../session/HeadlessMoveNotice";
import { SessionTitleSheet } from "../../session/SessionActions";
import { useSessionAttachments } from "../../session/SessionAttachments";
import { CompactionStatus, useSessionCompact } from "../../session/SessionCompaction";
import { BackgroundTasks, QueuedList, WorktreeContextLine } from "../../session/SessionParts";
import { Timeline, type TimelineOrigin } from "../../session/Timeline";
import { SessionCwdProvider } from "../../session/ToolCalls";
import { SessionTroubleNotice } from "../../session/TroubleNotice";
import { useMarkSeen } from "../../session/WorkerPane";
import { WorktreeAskCard } from "../../session/WorktreeCard";
import { TerminalDock, useTerminalActions } from "../../terminal/TerminalOverlay";
import { nameOf } from "../layoutH/names";
import { CreateSessionPopover } from "./CreateSessionPopover";
import { desktopAgentLabel } from "./DesktopStartControls";
import { MOD } from "./keys";
import { PinnedAsk, pinnedItems } from "./PinnedAsk";
import { SendBox, type SendBoxHandle } from "./SendBox";
import type { DesktopTaskCapabilities, DesktopTaskItem, DesktopWorkerItem } from "./taskModel";
import {
  LaunchedWorkersBlock,
  WaitingForWorkersLine,
  WorkerCountPill,
  WorkerStatusMarks,
} from "./WorkerCard";

const MIN_LEADER_PANE_PX = 420;

function withoutPending(turns: TurnView[]): TurnView[] {
  return turns.map((t) => ({
    ...t,
    blocks: t.blocks.filter((b) => !(b.kind === "interaction" && b.interaction.state === "pending")),
  }));
}

function leaderTabMark(
  hub: HubSnapshot,
  leader: Session,
  workers: readonly DesktopWorkerItem[],
): StatusMarkState {
  const own = workers.filter((w) => w.parentLeaderId === leader.id && !w.closed);
  if (own.some((w) => w.state === "error")) return "error";
  if (pinnedItems(hub, leader).length > 0 || own.some((w) => w.state === "needs")) return "needs";
  if (isSessionBusy(leader) || own.some((w) => w.state === "working")) return "working";
  if (leader.attention === "new") return "unread";
  if (leader.ended || leader.finishedAt != null) return "done";
  return "idle";
}

function leaderShortName(leader: Session, taskTitle: string): string {
  const raw = nameOf(leader);
  if (raw && raw !== taskTitle) return raw;
  return desktopAgentLabel(leader.agent);
}

const headerActionBtn =
  "inline-flex h-ctl-sm shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 text-xs font-medium text-secondary outline-none select-none transition-colors duration-fast hover:bg-hover hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45";

/**
 * Desktop Task Page (layout.md 13.5, design-system 4.2, 6, 7.4):
 * - 48 px task header: title, mono branch tag, +/- diff, Worker count pill,
 *   + Leader / + Worker (capability-gated), Finish button, and ⋯ menu.
 * - Single Leader: one full-width pane with no Leader sub-header.
 * - Multiple Leaders: side-by-side panes with per-Leader headers, automatically
 *   switching to a tab bar when available width per Leader drops below 420 px.
 * - Optional pushing `rightPanel` slot (Worker right panel in Slice 5).
 */
export function TaskWorkspace({
  task,
  caps,
  focusedLeaderId,
  openWorkerId,
  workerPanelOpen = false,
  inspector = false,
  rightPanel,
  onFocusLeader,
  onToggleWorkerPanel,
  onOpenWorker,
  onFocusWorker,
  onOpenSession,
  onReplaceSession,
  onAddLeader,
  onAddWorker,
  onLeaderCreated,
  onWorkerCreated,
  defaultCreateOpen,
  onFinishTask,
  onFinishLeader,
  onInspector,
  defaultContextOpen = false,
  composerStopping,
}: {
  task: DesktopTaskItem;
  caps: DesktopTaskCapabilities;
  focusedLeaderId?: string;
  openWorkerId?: string;
  workerPanelOpen?: boolean;
  inspector?: boolean;
  rightPanel?: ReactNode;
  onFocusLeader?: (leaderId: string) => void;
  onToggleWorkerPanel?: () => void;
  onOpenWorker: (workerId: string) => void;
  onFocusWorker?: () => void;
  onOpenSession: (id: string) => void;
  onReplaceSession?: (id: string) => void;
  onAddLeader?: () => void;
  onAddWorker?: () => void;
  onLeaderCreated?: (session: Session) => void;
  onWorkerCreated?: (session: Session) => void;
  defaultCreateOpen?: "leader" | "worker";
  onFinishTask?: (anchor?: HTMLElement | null) => void;
  onFinishLeader?: (leaderId: string, anchor?: HTMLElement | null) => void;
  onInspector?: () => void;
  defaultContextOpen?: boolean;
  composerStopping?: boolean;
}) {
  const hub = useHub();
  const localMachineId = useLocalMachine()?.machineId;
  const leaders = task.leaders.length > 0 ? task.leaders : task.allLeaders;
  const primaryLeader = leaders[0];

  const [selectedTabId, setSelectedTabId] = useState<string | undefined>(focusedLeaderId ?? primaryLeader?.id);
  const [paneWidth, setPaneWidth] = useState(0);
  const [renameLeader, setRenameLeader] = useState<Session | null>(null);
  const [headerNotice, setHeaderNotice] = useState<{ tone: NoticeTone; text: string }>();
  const leaderAreaRef = useRef<HTMLDivElement>(null);

  const activeLeaderId = useMemo(() => {
    if (selectedTabId && leaders.some((l) => l.id === selectedTabId)) return selectedTabId;
    if (focusedLeaderId && leaders.some((l) => l.id === focusedLeaderId)) return focusedLeaderId;
    return primaryLeader?.id;
  }, [focusedLeaderId, leaders, primaryLeader?.id, selectedTabId]);

  useEffect(() => {
    const el = leaderAreaRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const w = el.getBoundingClientRect().width;
      if (w > 0) setPaneWidth(w);
    };
    measure();
    const ro = new ResizeObserver((entries) => {
      const w = entries[0]?.contentRect.width ?? el.getBoundingClientRect().width;
      if (w > 0) setPaneWidth(w);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const useTabs = leaders.length > 1 && paneWidth > 0 && paneWidth / leaders.length < MIN_LEADER_PANE_PX;
  const shownLeaders = useTabs
    ? leaders.filter((l) => l.id === activeLeaderId)
    : leaders;

  const workerById = useMemo(
    () => new Map(task.workers.map((w) => [w.id, w])),
    [task.workers],
  );

  const primaryTerminal = useTerminalActions(primaryLeader, (tone, text) => setHeaderNotice({ tone, text }));
  const canRenamePrimary = Boolean(primaryLeader && sessionActions(hub.hub, primaryLeader).rename);
  const taskMachine = primaryLeader
    ? hub.machines.find((m) => m.id === primaryLeader.machineId || m.name === primaryLeader.machine)
    : undefined;
  const isLocalTask = Boolean(
    localMachineId &&
      primaryLeader &&
      (primaryLeader.machineId === localMachineId ||
        taskMachine?.id === localMachineId ||
        runsOnMachine(primaryLeader.id, localMachineId)),
  );
  const showMachineChip = Boolean(primaryLeader?.machine && !isLocalTask);

  const activeTabLeader = leaders.find((l) => l.id === activeLeaderId) ?? primaryLeader;
  const activeTabTerminal = useTerminalActions(activeTabLeader, (tone, text) => setHeaderNotice({ tone, text }));

  if (!primaryLeader) {
    return <EmptyState title="任务没有会话" detail="这个任务里的会话可能已经结束或不可用。" />;
  }

  return (
    <div data-task-workspace={task.id} className="flex h-full min-h-0 flex-row overflow-hidden bg-bg">
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <header
          data-task-header={task.id}
          className="flex h-12 shrink-0 items-center gap-2 border-b border-border bg-bg px-4"
        >
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <h1 className="min-w-0 truncate text-base font-medium text-text">{task.title}</h1>
            {task.branch ? (
              <span
                data-task-branch=""
                className="inline-flex shrink-0 items-center gap-1 rounded-sm bg-surface-sunken px-1.5 py-0.5 font-mono text-xs text-secondary"
              >
                <BranchIcon aria-hidden className="size-3 shrink-0 text-tertiary" />
                <span className="max-w-44 truncate">{task.branch}</span>
              </span>
            ) : null}
            {task.diff ? <DiffCounts added={task.diff.added} removed={task.diff.removed} /> : null}
            {showMachineChip && primaryLeader.machine ? (
              <MachineChip name={primaryLeader.machine} online={taskMachine?.online ?? true} label="" />
            ) : null}
          </div>

          <div className="flex shrink-0 items-center gap-1">
            {task.counts.total > 0 && onToggleWorkerPanel ? (
              <WorkerCountPill counts={task.counts} active={workerPanelOpen} onClick={onToggleWorkerPanel} />
            ) : null}
            {caps.canAddLeader && onLeaderCreated ? (
              <CreateSessionPopover
                kind="leader"
                task={task}
                tooltip="新建 Leader"
                defaultOpen={defaultCreateOpen === "leader"}
                onCreated={onLeaderCreated}
                trigger={
                  <button type="button" data-add-leader="" className={headerActionBtn}>
                    <AddIcon aria-hidden className="size-3.5" />
                    <span>Leader</span>
                  </button>
                }
              />
            ) : caps.canAddLeader && onAddLeader ? (
              <Tooltip label="新建 Leader">
                <button
                  type="button"
                  data-add-leader=""
                  onClick={onAddLeader}
                  className={headerActionBtn}
                >
                  <AddIcon aria-hidden className="size-3.5" />
                  <span>Leader</span>
                </button>
              </Tooltip>
            ) : null}
            {caps.canAddWorker && onWorkerCreated ? (
              <CreateSessionPopover
                kind="worker"
                task={task}
                defaultOwnerLeaderId={activeLeaderId}
                tooltip="新建 Worker"
                defaultOpen={defaultCreateOpen === "worker"}
                onCreated={onWorkerCreated}
                trigger={
                  <button type="button" data-add-worker="" className={headerActionBtn}>
                    <AddIcon aria-hidden className="size-3.5" />
                    <span>Worker</span>
                  </button>
                }
              />
            ) : caps.canAddWorker && onAddWorker ? (
              <Tooltip label="新建 Worker">
                <button
                  type="button"
                  data-add-worker=""
                  onClick={onAddWorker}
                  className={headerActionBtn}
                >
                  <AddIcon aria-hidden className="size-3.5" />
                  <span>Worker</span>
                </button>
              </Tooltip>
            ) : null}
            {caps.canFinish && !task.done && onFinishTask ? (
              <IconButton
                icon={CompleteIcon}
                size="sm"
                variant="ghost"
                label="完成任务"
                data-finish-task={task.id}
                onClick={(e) => onFinishTask(e.currentTarget)}
              />
            ) : null}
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
              {canRenamePrimary ? (
                <MenuItem icon={RenameIcon} onSelect={() => setRenameLeader(primaryLeader)}>
                  改名
                </MenuItem>
              ) : null}
              {primaryTerminal.focus ? (
                <MenuItem
                  icon={ComputerIcon}
                  disabled={primaryTerminal.busy}
                  onSelect={primaryTerminal.focus}
                >
                  在电脑上打开
                </MenuItem>
              ) : null}
              {onInspector ? (
                <MenuItem
                  icon={InspectorIcon}
                  shortcut={`${MOD}I`}
                  onSelect={onInspector}
                >
                  {inspector ? "收起检视" : "检视"}
                </MenuItem>
              ) : null}
            </Menu>
          </div>
        </header>

        {headerNotice ? (
          <div className="shrink-0 px-4 pt-2">
            <Notice tone={headerNotice.tone} onDismiss={() => setHeaderNotice(undefined)}>
              {headerNotice.text}
            </Notice>
          </div>
        ) : null}

        {useTabs ? (
          <div
            data-leader-tabs=""
            className="flex h-10 shrink-0 items-center gap-1 border-b border-border bg-bg px-3"
          >
            <div role="tablist" aria-label="Leader 标签" className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
              {leaders.map((leader) => {
                const selected = leader.id === activeLeaderId;
                const mark = leaderTabMark(hub, leader, task.workers);
                return (
                  <button
                    key={leader.id}
                    type="button"
                    role="tab"
                    aria-selected={selected}
                    data-leader-tab={leader.id}
                    onClick={() => {
                      setSelectedTabId(leader.id);
                      onFocusLeader?.(leader.id);
                    }}
                    className={cn(
                      "inline-flex h-ctl-sm shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-sm outline-none select-none transition-colors duration-fast focus-visible:ring-2 focus-visible:ring-focus/45",
                      selected
                        ? "bg-selected font-medium text-text"
                        : "text-secondary hover:bg-hover hover:text-text",
                    )}
                  >
                    <AgentMark agent={leader.agent} />
                    <span className="max-w-40 truncate">{leaderShortName(leader, task.title)}</span>
                    {mark !== "idle" ? <StatusMark state={mark} slot={false} /> : null}
                  </button>
                );
              })}
            </div>
            {activeTabLeader ? (
              <Menu
                trigger={
                  <IconButton
                    icon={MoreIcon}
                    size="sm"
                    variant="ghost"
                    label={`${leaderShortName(activeTabLeader, task.title)}的更多操作`}
                    data-leader-menu={activeTabLeader.id}
                    noTooltip
                  />
                }
              >
                {activeTabTerminal.open ? (
                  <MenuItem icon={TerminalIcon} onSelect={activeTabTerminal.open}>
                    打开终端
                  </MenuItem>
                ) : null}
                {activeTabTerminal.focus ? (
                  <MenuItem
                    icon={ComputerIcon}
                    disabled={activeTabTerminal.busy}
                    onSelect={activeTabTerminal.focus}
                  >
                    在电脑上打开
                  </MenuItem>
                ) : null}
                {caps.canFinish && !activeTabLeader.ended && onFinishLeader ? (
                  <MenuItem
                    icon={CompleteIcon}
                    onSelect={() => {
                      const anchor = document.querySelector<HTMLElement>(
                        `[data-leader-menu="${CSS.escape(activeTabLeader.id)}"]`,
                      );
                      onFinishLeader(activeTabLeader.id, anchor);
                    }}
                  >
                    完成 Leader
                  </MenuItem>
                ) : null}
              </Menu>
            ) : null}
          </div>
        ) : null}

        <div
          ref={leaderAreaRef}
          data-leader-area={useTabs ? "tabs" : leaders.length > 1 ? "columns" : "single"}
          className="flex min-h-0 flex-1 flex-row divide-x divide-border overflow-hidden"
        >
          {shownLeaders.map((leader) => (
            <LeaderColumn
              key={leader.id}
              task={task}
              leader={leader}
              workerById={workerById}
              showSubHeader={leaders.length > 1 && !useTabs}
              showOwnerLeaderOnCards={leaders.length > 1}
              focused={leader.id === activeLeaderId}
              openWorkerId={openWorkerId}
              canFinish={caps.canFinish && !leader.ended && Boolean(onFinishLeader)}
              onFocus={() => {
                setSelectedTabId(leader.id);
                onFocusLeader?.(leader.id);
              }}
              onOpenWorker={onOpenWorker}
              onFocusWorker={onFocusWorker}
              onOpenSession={onOpenSession}
              onReplaceSession={onReplaceSession}
              onFinishLeader={
                onFinishLeader
                  ? (anchor) => onFinishLeader(leader.id, anchor)
                  : undefined
              }
              defaultContextOpen={defaultContextOpen}
              composerStopping={composerStopping}
            />
          ))}
        </div>
      </div>

      {rightPanel}

      {renameLeader ? (
        <SessionTitleSheet session={renameLeader} onClose={() => setRenameLeader(null)} />
      ) : null}
    </div>
  );
}

function LeaderColumn({
  task,
  leader,
  workerById,
  showSubHeader,
  showOwnerLeaderOnCards,
  focused,
  openWorkerId,
  canFinish,
  onFocus,
  onOpenWorker,
  onFocusWorker,
  onOpenSession,
  onReplaceSession,
  onFinishLeader,
  defaultContextOpen,
  composerStopping,
}: {
  task: DesktopTaskItem;
  leader: Session;
  workerById: ReadonlyMap<string, DesktopWorkerItem>;
  showSubHeader: boolean;
  showOwnerLeaderOnCards: boolean;
  focused: boolean;
  openWorkerId?: string;
  canFinish: boolean;
  onFocus: () => void;
  onOpenWorker: (workerId: string) => void;
  onFocusWorker?: () => void;
  onOpenSession: (id: string) => void;
  onReplaceSession?: (id: string) => void;
  onFinishLeader?: (anchor?: HTMLElement | null) => void;
  defaultContextOpen?: boolean;
  composerStopping?: boolean;
}) {
  return (
    <section
      data-pane=""
      data-leader-pane={leader.id}
      data-focused={focused ? "" : undefined}
      onFocusCapture={onFocus}
      onPointerDownCapture={onFocus}
      className="flex min-h-0 min-w-0 flex-1 flex-col bg-bg"
    >
      <TerminalDock key={leader.id} sessionId={leader.id}>
        <LeaderColumnBody
          task={task}
          leader={leader}
          workerById={workerById}
          showSubHeader={showSubHeader}
          showOwnerLeaderOnCards={showOwnerLeaderOnCards}
          openWorkerId={openWorkerId}
          canFinish={canFinish}
          onOpenWorker={onOpenWorker}
          onFocusWorker={onFocusWorker}
          onOpenSession={onOpenSession}
          onReplaceSession={onReplaceSession}
          onFinishLeader={onFinishLeader}
          defaultContextOpen={defaultContextOpen}
          composerStopping={composerStopping}
        />
      </TerminalDock>
    </section>
  );
}

function LeaderColumnBody({
  task,
  leader,
  workerById,
  showSubHeader,
  showOwnerLeaderOnCards,
  openWorkerId,
  canFinish,
  onOpenWorker,
  onFocusWorker,
  onOpenSession,
  onReplaceSession,
  onFinishLeader,
  defaultContextOpen,
  composerStopping,
}: {
  task: DesktopTaskItem;
  leader: Session;
  workerById: ReadonlyMap<string, DesktopWorkerItem>;
  showSubHeader: boolean;
  showOwnerLeaderOnCards: boolean;
  openWorkerId?: string;
  canFinish: boolean;
  onOpenWorker: (workerId: string) => void;
  onFocusWorker?: () => void;
  onOpenSession: (id: string) => void;
  onReplaceSession?: (id: string) => void;
  onFinishLeader?: (anchor?: HTMLElement | null) => void;
  defaultContextOpen?: boolean;
  composerStopping?: boolean;
}) {
  const hub = useHub();
  const transport = useTransport();
  const detail = hub.details[leader.id];
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);
  const [terminalNotice, setTerminalNotice] = useState<{ tone: NoticeTone; text: string }>();
  const terminal = useTerminalActions(leader, (tone, text) => setTerminalNotice({ tone, text }));
  const box = useRef<SendBoxHandle>(null);
  const files = useSessionAttachments(leader.id, leader, hub.hub.role !== "readonly", box, setNotice);
  const [composerDraft] = useSessionDraft(transport, leader.id, `sendbox:${leader.id}`);
  const { entries: outgoing } = useOutgoingMessages(transport, leader.id, {
    detail,
    draft: leader.draft,
    composerDraft,
    working: leader.attention === "working",
  });
  const { scroller, onScroll, beginHold, endHold, atBottom, scrollToBottom } = useSessionScroll(leader.id);
  const compaction = useSessionCompact(hub.hub, leader, detail?.turns ?? []);
  const headlessMove = useHeadlessMoveController(leader);

  useMarkSeen(leader);
  useWatch(leader.id);

  const ownWorkers = useMemo(
    () => task.workers.filter((w) => w.parentLeaderId === leader.id),
    [leader.id, task.workers],
  );
  const ownCounts = useMemo(() => workerCountsOf(ownWorkers), [ownWorkers]);
  const waitingForWorkers = leaderWaitingForWorkers(hub, leader, task.workers);
  const working = isSessionBusy(leader);
  const hasPinnedAsk = pinnedItems(hub, leader).length > 0;
  const label = leaderShortName(leader, task.title);

  // Workers attached to this Leader that weren't referenced by any turn.launchedWorkers (e.g. legacy hubs).
  const unanchoredWorkerIds = useMemo(() => {
    const anchored = new Set<string>();
    for (const turn of compaction.turns) {
      for (const wid of turn.launchedWorkers ?? []) anchored.add(wid);
    }
    return ownWorkers.filter((w) => !anchored.has(w.id)).map((w) => w.id);
  }, [compaction.turns, ownWorkers]);

  const origin: TimelineOrigin | undefined = task.byKeeper
    ? { kind: "keeper", label: task.keeperName ?? `${task.projectName} Keeper` }
    : undefined;

  const failText = (text: string) => setNotice({ tone: "error", text });
  const handleRetryOutgoing = (localId: string) => {
    void retryOutgoingMessage(transport, leader.id, localId, {
      onRestore: (text, error) => {
        if (putBack(error)) box.current?.appendDraft(text);
        if (error instanceof ScreenUnrecognizedError) {
          box.current?.showScreenUnrecognized(failureText("没发出去", error));
        } else {
          setNotice({ tone: "error", text: failureText("没发出去", error) });
        }
      },
    });
  };

  if (!detail) {
    return <EmptyState title="会话不在了" detail="它可能已经被删除，或者在没连上的 Firelink 上。" />;
  }

  return (
    <div {...files.dropHandlers} className="relative flex h-full min-h-0 flex-col">
      {showSubHeader ? (
        <div
          data-leader-header={leader.id}
          className="flex h-10 shrink-0 items-center gap-2 border-b border-border bg-bg px-3"
        >
          <AgentMark agent={leader.agent} />
          <span className="min-w-0 truncate text-sm font-medium text-text">
            {label === desktopAgentLabel(leader.agent)
              ? label
              : `${desktopAgentLabel(leader.agent)} · ${label}`}
          </span>
          {working ? (
            <span className="shrink-0 text-xs text-secondary">工作中</span>
          ) : (
            <WorkerStatusMarks counts={ownCounts} />
          )}
          <span className="flex-1" />
          <Menu
            trigger={
              <IconButton
                icon={MoreIcon}
                size="sm"
                variant="ghost"
                label={`${label}的更多操作`}
                data-leader-menu={leader.id}
                noTooltip
              />
            }
          >
            {terminal.open ? (
              <MenuItem icon={TerminalIcon} onSelect={terminal.open}>
                打开终端
              </MenuItem>
            ) : null}
            {terminal.focus ? (
              <MenuItem icon={ComputerIcon} disabled={terminal.busy} onSelect={terminal.focus}>
                在电脑上打开
              </MenuItem>
            ) : null}
            {canFinish && onFinishLeader ? (
              <MenuItem
                icon={CompleteIcon}
                onSelect={() => {
                  const anchor = document.querySelector<HTMLElement>(
                    `[data-leader-menu="${CSS.escape(leader.id)}"]`,
                  );
                  onFinishLeader(anchor);
                }}
              >
                完成 Leader
              </MenuItem>
            ) : null}
          </Menu>
        </div>
      ) : null}

      <HeadlessMoveNotice
        session={leader}
        controller={headlessMove}
        onOpenSession={onOpenSession}
        onReplaceSession={onReplaceSession ?? onOpenSession}
      />

      <div
        ref={scroller}
        onScroll={onScroll}
        data-session-scroller=""
        className={hasPinnedAsk ? "min-h-0 flex-initial overflow-y-auto" : "min-h-0 flex-1 overflow-y-auto"}
      >
        <div
          className={
            hasPinnedAsk
              ? "mx-auto flex w-full max-w-chat flex-col gap-3 px-4 pt-4 pb-2"
              : "mx-auto flex w-full max-w-chat flex-col gap-3 px-4 py-4"
          }
        >
          <WorktreeContextLine worktree={leader.worktree} />
          <MovedFromLine session={leader} onOpenSession={onOpenSession} />
          <EarlierTurns
            key={leader.id}
            sessionId={leader.id}
            hasEarlier={detail.hasEarlier}
            onBeforeLoad={beginHold}
            onAfterLoad={endHold}
          />
          <Timeline
            turns={withoutPending(compaction.turns)}
            outgoing={outgoing}
            session={leader}
            cwd={leader.cwd}
            live={working && !compaction.compacting}
            now={hub.now}
            origin={origin}
            hideInternalWakes
            renderLaunchedWorkers={(workerIds) => (
              <LaunchedWorkersBlock
                workerIds={workerIds}
                workerById={workerById}
                now={hub.now}
                selectedWorkerId={openWorkerId}
                showOwnerLeader={showOwnerLeaderOnCards}
                onSelect={onOpenWorker}
              />
            )}
            waitingForWorkers={
              waitingForWorkers ? <WaitingForWorkersLine counts={ownCounts} /> : undefined
            }
            onOpenSession={(id) => (workerById.has(id) ? onOpenWorker(id) : onOpenSession(id))}
            onOpenTerminal={terminal.open}
            onRetryOutgoing={handleRetryOutgoing}
            onRespond={(interactionId, resolution) => transport.respond(leader.id, interactionId, resolution)}
          />
          {unanchoredWorkerIds.length > 0 ? (
            <LaunchedWorkersBlock
              workerIds={unanchoredWorkerIds}
              workerById={workerById}
              now={hub.now}
              selectedWorkerId={openWorkerId}
              showOwnerLeader={showOwnerLeaderOnCards}
              onSelect={onOpenWorker}
            />
          ) : null}
          <CompactionStatus
            status={compaction.status}
            onRetry={compaction.retry}
            retryDisabled={compaction.retryDisabled}
          />
          <BackgroundTasks session={leader} tasks={detail.background} onError={failText} />
          <QueuedList
            session={leader}
            queued={detail.queued}
            onWithdrawn={(taken) => {
              box.current?.appendDraft(taken);
              setNotice({ tone: "done", text: "已撤回，放回输入框了" });
            }}
            onError={failText}
          />
        </div>
      </div>

      <div className="relative shrink-0 bg-bg">
        <div
          aria-hidden
          className="pointer-events-none absolute inset-x-0 bottom-full z-10 h-6 bg-linear-to-t from-bg to-transparent"
        />
        <ScrollToBottomButton visible={!atBottom} onClick={scrollToBottom} />
        <SessionCwdProvider cwd={leader.cwd}>
          <PinnedAsk
            key={leader.id}
            session={leader}
            openWorkerId={openWorkerId}
            className="mx-auto w-full max-w-chat px-4 pt-1 pb-2"
            onOpenWorker={onOpenWorker}
            onFocusWorker={onFocusWorker}
            onOpenTerminal={terminal.open}
            onReceiptSettled={() => box.current?.focus()}
          />
        </SessionCwdProvider>
        <div className="mx-auto flex w-full max-w-chat flex-col gap-2 px-4 pt-2 pb-3">
          {terminalNotice ? (
            <Notice tone={terminalNotice.tone} onDismiss={() => setTerminalNotice(undefined)}>
              {terminalNotice.text}
            </Notice>
          ) : null}
          {notice ? (
            <Notice tone={notice.tone} onDismiss={() => setNotice(null)}>
              {notice.text}
            </Notice>
          ) : null}
          <SessionTroubleNotice session={leader} />
          <WorktreeAskCard session={leader} />
          {leader.ended ? (
            hasUserTrouble(hub, leader) && leader.trouble?.kind === "interrupted" ? null : (
              <LeaderEndedBar session={leader} />
            )
          ) : (
            <SendBox
              ref={box}
              session={leader}
              name={label}
              placeholder="跟 Leader 说…"
              files={files}
              showOutgoing
              needs={hasPinnedAsk || leader.attention === "waiting"}
              onOpenTerminal={terminal.open}
              onSentBubble={() => requestAnimationFrame(scrollToBottom)}
              defaultContextOpen={defaultContextOpen}
              compactRing={compaction.ring}
              stopping={composerStopping}
            />
          )}
        </div>
      </div>
      {files.overlay}
    </div>
  );
}

function LeaderEndedBar({ session }: { session: Session }) {
  const hub = useHub();
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!session.caps.resume) return <Notice tone="info">已完成</Notice>;
  const env = sessionEnv(hub, session.id);
  const startingHerdr = Boolean(
    !error && env && (env.hostState === "starting" || (busy && env.launchable && env.hostState === "down")),
  );
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center gap-2">
        <span className="min-w-0 flex-1 text-sm text-secondary">已完成。对话记录还在。</span>
        <Button
          size="sm"
          busy={busy}
          onClick={() => {
            setBusy(true);
            setError(null);
            transport
              .resumeSession(session.id)
              .catch((e: unknown) => setError(failureText("没恢复成", e, "，再点一次")))
              .finally(() => setBusy(false));
          }}
        >
          恢复
        </Button>
      </div>
      {startingHerdr ? (
        <Notice tone="progress">正在启动 herdr…</Notice>
      ) : error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}
