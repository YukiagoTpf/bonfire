import { useEffect, useRef, useState } from "react";

import { useHub, useTransport, useWatch } from "@/model/hub";
import { retryOutgoingMessage, useOutgoingMessages } from "@/model/outgoingMessages";
import { sessionEnv } from "@/model/selectors";
import { isSessionBusy } from "@/model/tasks";
import { ScreenUnrecognizedError, failureText, putBack } from "@/model/transport";
import { hasUserTrouble } from "@/model/trouble";
import type { SessionView as Session, TurnView } from "@/model/types";
import { useSessionDraft } from "@/model/useSessionDraft";
import { AgentMark } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { EmptyState } from "@/ui/EmptyState";
import { AddIcon, BackIcon, CloseIcon, CompleteIcon, WorkerIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";
import { Tooltip } from "@/ui/Tooltip";

import { EarlierTurns, ScrollToBottomButton, useSessionScroll } from "../../session/EarlierTurns";
import { HeadlessMoveNotice, MovedFromLine, useHeadlessMoveController } from "../../session/HeadlessMoveNotice";
import { useSessionAttachments } from "../../session/SessionAttachments";
import { CompactionStatus, useSessionCompact } from "../../session/SessionCompaction";
import { BackgroundTasks, QueuedList, WorktreeContextLine } from "../../session/SessionParts";
import { Timeline, type TimelineOrigin } from "../../session/Timeline";
import { SessionCwdProvider } from "../../session/ToolCalls";
import { SessionTroubleNotice } from "../../session/TroubleNotice";
import { useMarkSeen } from "../../session/WorkerPane";
import { TerminalDock, useTerminalActions } from "../../terminal/TerminalOverlay";
import { nameOf } from "../layoutH/names";
import { CreateSessionPopover } from "./CreateSessionPopover";
import { desktopAgentLabel } from "./DesktopStartControls";
import { PinnedAsk, pinnedItems } from "./PinnedAsk";
import { SendBox, type SendBoxHandle } from "./SendBox";
import type { DesktopTaskCapabilities, DesktopTaskItem, DesktopWorkerItem } from "./taskModel";
import { CompletedWorkersRow, WorkerCard } from "./WorkerCard";

export type WorkerPanelMode = { kind: "list" } | { kind: "worker"; workerId: string };

function withoutPending(turns: TurnView[]): TurnView[] {
  return turns.map((t) => ({
    ...t,
    blocks: t.blocks.filter((b) => !(b.kind === "interaction" && b.interaction.state === "pending")),
  }));
}

function leaderDisplayName(leader: Session, taskTitle: string): string {
  const raw = nameOf(leader);
  if (raw && raw !== taskTitle) return raw;
  return desktopAgentLabel(leader.agent);
}

/**
 * Desktop Worker right panel (layout.md 13.6, design-system 7.4):
 * - Pushing flex sibling (380 px <=1280, 400 px at 1440, 460 px at 1920) via `w-worker-panel`.
 * - Mutually exclusive with `IInspector` (managed by `PcI`).
 * - List mode: Worker icon, 「Worker」, total count, `+` (gated by `canAddWorker`), close;
 *   open Workers sorted error > needs > working > stopped, completed folded as 「已完成 N」.
 * - Conversation mode: Back to list, agent mark, title, agent name (tooltip `Leader：<name>`),
 *   Finish (gated by `canFinish`), close; Leader origin bubble, Worker approval cards,
 *   and 「跟 Worker 说…」 composer sending directly via `transport.send` (never triggers takeover).
 */
export function WorkerPanel({
  task,
  mode,
  caps,
  focused = false,
  focusSignal = 0,
  onModeChange,
  onFocus,
  onClose,
  onAddWorker,
  onWorkerCreated,
  defaultOwnerLeaderId,
  onFinishWorker,
  onOpenSession,
  onReplaceSession,
  defaultContextOpen = false,
  composerStopping,
}: {
  task: DesktopTaskItem;
  mode: WorkerPanelMode;
  caps: DesktopTaskCapabilities;
  focused?: boolean;
  focusSignal?: number;
  onModeChange: (next: WorkerPanelMode) => void;
  onFocus?: () => void;
  onClose: () => void;
  onAddWorker?: () => void;
  onWorkerCreated?: (session: Session) => void;
  defaultOwnerLeaderId?: string;
  onFinishWorker?: (workerId: string, anchor?: HTMLElement | null) => void;
  onOpenSession: (id: string) => void;
  onReplaceSession?: (id: string) => void;
  defaultContextOpen?: boolean;
  composerStopping?: boolean;
}) {
  const hub = useHub();
  const activeWorker =
    mode.kind === "worker" ? task.workers.find((w) => w.id === mode.workerId) : undefined;

  if (mode.kind === "worker" && activeWorker) {
    const parentLeader =
      task.allLeaders.find((l) => l.id === activeWorker.parentLeaderId) ??
      task.leaders[0];
    const parentLeaderName = parentLeader
      ? leaderDisplayName(parentLeader, task.title)
      : activeWorker.parentLeaderName;

    return (
      <aside
        data-worker-panel={activeWorker.id}
        data-worker-panel-mode="conversation"
        data-pane=""
        data-focused={focused ? "" : undefined}
        aria-label={`Worker：${activeWorker.title}`}
        onFocusCapture={onFocus}
        onPointerDownCapture={onFocus}
        className="flex h-full min-h-0 w-worker-panel shrink-0 flex-col border-l border-border bg-bg"
      >
        <TerminalDock key={activeWorker.id} sessionId={activeWorker.id}>
          <WorkerConversationBody
            worker={activeWorker}
            parentLeader={parentLeader}
            parentLeaderName={parentLeaderName}
            caps={caps}
            focusSignal={focusSignal}
            onBack={() => onModeChange({ kind: "list" })}
            onOpenWorker={(id) => onModeChange({ kind: "worker", workerId: id })}
            onClose={onClose}
            onFinishWorker={onFinishWorker}
            onOpenSession={onOpenSession}
            onReplaceSession={onReplaceSession}
            defaultContextOpen={defaultContextOpen}
            composerStopping={composerStopping}
          />
        </TerminalDock>
      </aside>
    );
  }

  const openWorkers = task.workers.filter((w) => !w.closed);
  const closedWorkers = task.workers.filter((w) => w.closed);
  const showOwnerLeader = task.leaders.length > 1;

  return (
    <aside
      data-worker-panel="list"
      data-worker-panel-mode="list"
      data-pane=""
      data-focused={focused ? "" : undefined}
      aria-label="Worker 列表"
      onFocusCapture={onFocus}
      onPointerDownCapture={onFocus}
      className="flex h-full min-h-0 w-worker-panel shrink-0 flex-col border-l border-border bg-bg"
    >
      <header className="flex h-12 shrink-0 items-center gap-2 border-b border-border px-3">
        <WorkerIcon aria-hidden className="size-4 shrink-0 text-secondary" />
        <h2 className="text-sm font-medium text-text">Worker</h2>
        <span className="text-xs text-secondary tabular-nums">{task.workers.length}</span>
        <span className="flex-1" />
        {caps.canAddWorker && onWorkerCreated ? (
          <CreateSessionPopover
            kind="worker"
            task={task}
            defaultOwnerLeaderId={defaultOwnerLeaderId}
            tooltip="新建 Worker"
            onCreated={onWorkerCreated}
            trigger={
              <IconButton
                icon={AddIcon}
                size="sm"
                variant="ghost"
                label="新建 Worker"
                noTooltip
                data-panel-add-worker=""
              />
            }
          />
        ) : caps.canAddWorker && onAddWorker ? (
          <IconButton
            icon={AddIcon}
            size="sm"
            variant="ghost"
            label="新建 Worker"
            data-panel-add-worker=""
            onClick={onAddWorker}
          />
        ) : null}
        <IconButton
          icon={CloseIcon}
          size="sm"
          variant="ghost"
          label="关闭"
          hint="Esc"
          data-close-worker-panel=""
          onClick={onClose}
        />
      </header>

      <ScrollArea
        aria-label="Worker 列表"
        className="min-h-0 flex-1"
        viewportClassName="*:min-w-0! *:w-full"
        edgeFade
        fadeFrom="bg"
      >
        <div className="flex flex-col gap-2 p-3">
          {openWorkers.map((worker) => (
            <WorkerCard
              key={worker.id}
              worker={worker}
              now={hub.now}
              showOwnerLeader={showOwnerLeader}
              onSelect={(id) => onModeChange({ kind: "worker", workerId: id })}
            />
          ))}
          {closedWorkers.length > 0 ? (
            <CompletedWorkersRow
              workers={closedWorkers}
              now={hub.now}
              showOwnerLeader={showOwnerLeader}
              labelMode="text"
              onSelect={(id) => onModeChange({ kind: "worker", workerId: id })}
            />
          ) : null}
          {task.workers.length === 0 ? (
            <EmptyState title="当前没有 Worker" detail="这个任务里的 Worker 会列在这里。" />
          ) : null}
        </div>
      </ScrollArea>
    </aside>
  );
}

function WorkerConversationBody({
  worker,
  parentLeader,
  parentLeaderName,
  caps,
  focusSignal,
  onBack,
  onOpenWorker,
  onClose,
  onFinishWorker,
  onOpenSession,
  onReplaceSession,
  defaultContextOpen,
  composerStopping,
}: {
  worker: DesktopWorkerItem;
  parentLeader?: Session;
  parentLeaderName?: string;
  caps: DesktopTaskCapabilities;
  focusSignal: number;
  onBack: () => void;
  onOpenWorker: (workerId: string) => void;
  onClose: () => void;
  onFinishWorker?: (workerId: string, anchor?: HTMLElement | null) => void;
  onOpenSession: (id: string) => void;
  onReplaceSession?: (id: string) => void;
  defaultContextOpen?: boolean;
  composerStopping?: boolean;
}) {
  const hub = useHub();
  const transport = useTransport();
  const session = worker.session;
  const detail = hub.details[session.id];
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);
  const [terminalNotice, setTerminalNotice] = useState<{ tone: NoticeTone; text: string }>();
  const terminal = useTerminalActions(session, (tone, text) => setTerminalNotice({ tone, text }));
  const box = useRef<SendBoxHandle>(null);
  const containerRef = useRef<HTMLDivElement>(null);
  const files = useSessionAttachments(session.id, session, hub.hub.role !== "readonly", box, setNotice);
  const [composerDraft] = useSessionDraft(transport, session.id, `sendbox:${session.id}`);
  const { entries: outgoing } = useOutgoingMessages(transport, session.id, {
    detail,
    draft: session.draft,
    composerDraft,
    working: session.attention === "working",
  });
  const { scroller, onScroll, beginHold, endHold, atBottom, scrollToBottom } = useSessionScroll(session.id);
  const compaction = useSessionCompact(hub.hub, session, detail?.turns ?? []);
  const headlessMove = useHeadlessMoveController(session);

  useMarkSeen(session);
  useWatch(session.id);

  useEffect(() => {
    if (focusSignal <= 0) return;
    const askButton = containerRef.current?.querySelector<HTMLElement>("[data-pinned-ask] button:not(:disabled)");
    if (askButton) {
      askButton.scrollIntoView({ block: "nearest" });
      askButton.focus();
      return;
    }
    box.current?.focus();
  }, [focusSignal]);

  const working = isSessionBusy(session);
  const hasPinnedAsk = pinnedItems(hub, session).length > 0;
  const agentName = desktopAgentLabel(session.agent);

  const origin: TimelineOrigin | undefined = parentLeader
    ? {
        kind: "leader",
        label: parentLeaderName || desktopAgentLabel(parentLeader.agent),
        agent: parentLeader.agent,
      }
    : undefined;

  const failText = (text: string) => setNotice({ tone: "error", text });
  const handleRetryOutgoing = (localId: string) => {
    void retryOutgoingMessage(transport, session.id, localId, {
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

  return (
    <div ref={containerRef} {...files.dropHandlers} className="relative flex h-full min-h-0 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-1.5 border-b border-border px-2">
        <IconButton
          icon={BackIcon}
          size="sm"
          variant="ghost"
          label="全部 Worker"
          data-worker-panel-back=""
          onClick={onBack}
        />
        <AgentMark agent={session.agent} />
        <h2 className="min-w-0 flex-1 truncate text-sm font-medium text-text">{worker.title}</h2>
        {parentLeaderName ? (
          <Tooltip label={`Leader：${parentLeaderName}`}>
            <span data-worker-agent-name="" className="shrink-0 text-xs text-secondary">
              {agentName}
            </span>
          </Tooltip>
        ) : (
          <span data-worker-agent-name="" className="shrink-0 text-xs text-secondary">
            {agentName}
          </span>
        )}
        {caps.canFinish && !worker.closed && onFinishWorker ? (
          <IconButton
            icon={CompleteIcon}
            size="sm"
            variant="ghost"
            label="完成 Worker"
            data-finish-worker={worker.id}
            onClick={(e) => onFinishWorker(worker.id, e.currentTarget)}
          />
        ) : null}
        <IconButton
          icon={CloseIcon}
          size="sm"
          variant="ghost"
          label="关闭"
          hint="Esc"
          data-close-worker-panel=""
          onClick={onClose}
        />
      </header>

      <HeadlessMoveNotice
        session={session}
        controller={headlessMove}
        onOpenSession={onOpenSession}
        onReplaceSession={onReplaceSession ?? onOpenSession}
      />

      {!detail ? (
        <div className="flex min-h-0 flex-1 items-center justify-center p-4">
          <EmptyState title="会话不在了" detail="这个 Worker 可能已经结束，或者在没连上的 Firelink 上。" />
        </div>
      ) : (
        <>
          <div
            ref={scroller}
            onScroll={onScroll}
            data-session-scroller=""
            className={hasPinnedAsk ? "min-h-0 flex-initial overflow-y-auto" : "min-h-0 flex-1 overflow-y-auto"}
          >
            <div
              className={
                hasPinnedAsk
                  ? "flex w-full flex-col gap-3 px-4 pt-4 pb-2"
                  : "flex w-full flex-col gap-3 px-4 py-4"
              }
            >
              <WorktreeContextLine worktree={session.worktree} />
              <MovedFromLine session={session} onOpenSession={onOpenSession} />
              <EarlierTurns
                key={session.id}
                sessionId={session.id}
                hasEarlier={detail.hasEarlier}
                onBeforeLoad={beginHold}
                onAfterLoad={endHold}
              />
              <Timeline
                turns={withoutPending(compaction.turns)}
                outgoing={outgoing}
                session={session}
                cwd={session.cwd}
                live={working && !compaction.compacting}
                now={hub.now}
                origin={origin}
                hideInternalWakes
                onOpenSession={onOpenSession}
                onOpenTerminal={terminal.open}
                onRetryOutgoing={handleRetryOutgoing}
                onRespond={(interactionId, resolution) => transport.respond(session.id, interactionId, resolution)}
              />
              <CompactionStatus
                status={compaction.status}
                onRetry={compaction.retry}
                retryDisabled={compaction.retryDisabled}
              />
              <BackgroundTasks session={session} tasks={detail.background} onError={failText} />
              <QueuedList
                session={session}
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
            <SessionCwdProvider cwd={session.cwd}>
              <PinnedAsk
                key={session.id}
                session={session}
                className="px-3 pt-1 pb-2"
                onOpenWorker={onOpenWorker}
                onOpenTerminal={terminal.open}
                onReceiptSettled={() => box.current?.focus()}
              />
            </SessionCwdProvider>
            <div className="flex flex-col gap-2 px-3 pt-2 pb-3">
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
              <SessionTroubleNotice session={session} />
              {session.ended ? (
                hasUserTrouble(hub, session) && session.trouble?.kind === "interrupted" ? null : (
                  <WorkerEndedBar session={session} />
                )
              ) : (
                <SendBox
                  ref={box}
                  session={session}
                  name={worker.title}
                  placeholder="跟 Worker 说…"
                  stacked
                  files={files}
                  showOutgoing
                  needs={hasPinnedAsk || session.attention === "waiting"}
                  onOpenTerminal={terminal.open}
                  onSentBubble={() => requestAnimationFrame(scrollToBottom)}
                  defaultContextOpen={defaultContextOpen}
                  compactRing={compaction.ring}
                  stopping={composerStopping}
                />
              )}
            </div>
          </div>
        </>
      )}
      {files.overlay}
    </div>
  );
}

function WorkerEndedBar({ session }: { session: Session }) {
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
          恢复会话
        </Button>
      </div>
      {startingHerdr ? <Notice tone="info">正在启动电脑上的会话宿主…</Notice> : null}
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}
