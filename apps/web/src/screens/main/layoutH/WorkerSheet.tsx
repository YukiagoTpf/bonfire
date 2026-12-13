import { useEffect, useMemo } from "react";

import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { taskSessionTitle, type TaskWorkerEntry } from "@/model/tasks";
import type { TurnView } from "@/model/types";
import { agentName } from "@/model/words";
import { useBackHandler } from "@/ui/back";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { AddIcon, BackIcon, CloseIcon, CompleteIcon, WorkerIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { OverlaySheet, OverlaySheetClose, OverlaySheetTitle } from "@/ui/Overlay";
import { Tooltip } from "@/ui/Tooltip";

import { SessionView } from "../../session/SessionView";
import { CompletedWorkersFold, OriginPromptBubble, PhoneWorkerCard } from "./PhoneWorkerCard";
import { AgentCircle } from "./SwipeableTaskRow";
import "./safeArea.css";

/**
 * Bottom sheet for a task's Workers (docs/layout.md 13.6, 14.2, 14.6):
 * - List view: Worker icon, 「Worker」, total count, optional 「+」, active Worker cards,
 *   and collapsed 「已完成 N」.
 * - Conversation view (full-height fill): back to list, agent icon, Worker title,
 *   「agent · machine」, optional Finish button, Leader origin bubble, cards, and
 *   「跟 Worker 说…」 composer sending via `transport.send` without takeover.
 * - When `contained` is true (Fold / iPad right task pane, layout 14.6), slides up
 *   inside the task pane so the left Home column stays visible and interactive.
 */
export function WorkerSheet({
  open,
  onOpenChange,
  workers,
  activeWorkerId,
  onSelectWorker,
  multiLeader,
  leaderNames,
  machineName,
  canAddWorker,
  canFinish,
  safeBottom = false,
  contained = false,
  onAddWorker,
  onFinishWorker,
  onOpenSession,
  onOpenProject,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  workers: readonly TaskWorkerEntry[];
  activeWorkerId: string | null;
  onSelectWorker: (workerId: string | null) => void;
  multiLeader: boolean;
  leaderNames: ReadonlyMap<string, string>;
  machineName: string;
  canAddWorker: boolean;
  canFinish: boolean;
  safeBottom?: boolean;
  /** Mount inside the parent task pane (Fold / iPad split view, layout 14.6). */
  contained?: boolean;
  onAddWorker?: () => void;
  onFinishWorker?: (worker: TaskWorkerEntry) => void;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
}) {
  const hub = useHub();
  const activeEntry = useMemo(
    () => (activeWorkerId ? workers.find((w) => w.id === activeWorkerId) : undefined),
    [activeWorkerId, workers],
  );
  const activeSession = activeWorkerId ? sessionById(hub, activeWorkerId) : undefined;
  const parentLeader = activeSession?.parentId ? sessionById(hub, activeSession.parentId) : undefined;
  const parentLeaderName = parentLeader
    ? taskSessionTitle(parentLeader)
    : activeEntry
      ? leaderNames.get(activeEntry.parentLeaderId)
      : undefined;

  const activeWorkers = useMemo(() => workers.filter((w) => !w.closed), [workers]);
  const closedWorkers = useMemo(() => workers.filter((w) => w.closed), [workers]);
  const showingConversation = Boolean(activeWorkerId && activeSession);

  // Back gesture / Escape support for contained Fold/iPad right-pane sheet.
  useBackHandler(
    Boolean(contained && open),
    () => {
      if (showingConversation) {
        onSelectWorker(null);
        return true;
      }
      onOpenChange(false);
      return true;
    },
  );

  useEffect(() => {
    if (!contained || !open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      if (showingConversation) onSelectWorker(null);
      else onOpenChange(false);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [contained, onOpenChange, onSelectWorker, open, showingConversation]);

  const handleOpenChange = (next: boolean) => {
    if (!next) onSelectWorker(null);
    onOpenChange(next);
  };

  const renderOriginPrompt = (turn: TurnView, index: number) => {
    if (index !== 0 || turn.cause === "you" || !turn.prompt) return null;
    return (
      <OriginPromptBubble
        sender={{
          kind: "leader",
          agent: parentLeader?.agent ?? "claude",
          name: parentLeaderName ?? "Leader",
        }}
        text={turn.prompt}
        attachments={turn.attachments}
      />
    );
  };

  const canFinishActive = Boolean(
    canFinish &&
      onFinishWorker &&
      activeEntry &&
      !activeEntry.closed &&
      activeSession &&
      !activeSession.ended &&
      !activeSession.paneUnverified,
  );

  const workerTitle = activeEntry?.title ?? (activeSession ? taskSessionTitle(activeSession) : "Worker");
  const workerMachine = activeSession?.machine || machineName;
  const workerMetaLine = activeSession
    ? [agentName(activeSession.agent), workerMachine].filter(Boolean).join(" · ")
    : "";

  const closeButton = contained ? (
    <IconButton
      icon={CloseIcon}
      label="关闭 Worker 面板"
      size="sm"
      shape="round"
      variant="ghost"
      noTooltip
      onClick={() => handleOpenChange(false)}
    />
  ) : (
    <OverlaySheetClose
      render={
        <IconButton
          icon={CloseIcon}
          label="关闭 Worker 面板"
          size="sm"
          shape="round"
          variant="ghost"
          noTooltip
        />
      }
    />
  );

  const titleNode = showingConversation && activeSession ? (
    <div className="flex min-w-0 flex-1 items-center gap-2">
      <IconButton
        icon={BackIcon}
        label="返回 Worker 列表"
        size="sm"
        shape="round"
        variant="ghost"
        onClick={() => onSelectWorker(null)}
      />
      <AgentCircle agent={activeSession.agent} />
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-base font-medium text-text">{workerTitle}</span>
        {workerMetaLine ? (
          parentLeaderName ? (
            <Tooltip label={`归属 Leader：${parentLeaderName}`}>
              <span className="truncate text-xs text-tertiary">{workerMetaLine}</span>
            </Tooltip>
          ) : (
            <span className="truncate text-xs text-tertiary">{workerMetaLine}</span>
          )
        ) : null}
      </div>
    </div>
  ) : (
    <div className="flex min-w-0 flex-1 items-center gap-2">
      <WorkerIcon aria-hidden className="size-4 shrink-0 text-secondary" />
      <span className="text-base font-medium text-text">Worker</span>
      <span className="text-xs text-tertiary tabular-nums">{workers.length}</span>
    </div>
  );

  const headerBar = (
    <div
      data-worker-sheet-header={showingConversation ? "conversation" : "list"}
      className="flex h-12 shrink-0 items-center gap-1 border-b-hairline border-border px-3"
    >
      {contained ? (
        <div className="flex min-w-0 flex-1 items-center">{titleNode}</div>
      ) : (
        <OverlaySheetTitle className="min-w-0 flex-1">{titleNode}</OverlaySheetTitle>
      )}
      {showingConversation && canFinishActive && activeEntry && onFinishWorker ? (
        <IconButton
          icon={CompleteIcon}
          label={`完成 Worker ${workerTitle}`}
          size="sm"
          shape="round"
          variant="ghost"
          onClick={() => onFinishWorker(activeEntry)}
        />
      ) : null}
      {!showingConversation && canAddWorker && onAddWorker ? (
        <IconButton
          icon={AddIcon}
          label="新建 Worker"
          size="sm"
          shape="round"
          variant="ghost"
          onClick={() => {
            handleOpenChange(false);
            onAddWorker();
          }}
        />
      ) : null}
      {closeButton}
    </div>
  );

  const listBody = (
    <div data-worker-sheet-list="" className="flex flex-col gap-2">
      {activeWorkers.length > 0 ? (
        <div className="flex flex-col gap-1.5">
          {activeWorkers.map((entry) => (
            <PhoneWorkerCard
              key={entry.id}
              hub={hub}
              entry={entry}
              parentLeaderName={multiLeader ? leaderNames.get(entry.parentLeaderId) : undefined}
              onOpen={(id) => onSelectWorker(id)}
            />
          ))}
        </div>
      ) : closedWorkers.length === 0 ? (
        <EmptyState
          title="没有 Worker"
          detail={canAddWorker ? "可以从这里新建一个 Worker。" : "Leader 分配子任务后会显示在这里。"}
          action={
            canAddWorker && onAddWorker ? (
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  handleOpenChange(false);
                  onAddWorker();
                }}
              >
                <AddIcon aria-hidden />
                新建 Worker
              </Button>
            ) : undefined
          }
        />
      ) : null}
      <CompletedWorkersFold
        hub={hub}
        workers={closedWorkers}
        variant="sheet"
        leaderNames={multiLeader ? leaderNames : undefined}
        onOpenWorker={(id) => onSelectWorker(id)}
      />
    </div>
  );

  const conversationBody = activeSession ? (
    <div data-worker-sheet-conversation={activeSession.id} className="flex min-h-0 flex-1 flex-col">
      <SessionView
        key={activeSession.id}
        sessionId={activeSession.id}
        header={false}
        showTerminalStrip={false}
        teamTab={false}
        composerMode="phone"
        composerPlaceholder="跟 Worker 说…"
        showConnection={false}
        safeBottom={safeBottom}
        hideInternalWakes
        renderOriginPrompt={renderOriginPrompt}
        onOpenSession={onOpenSession}
        onOpenProject={onOpenProject}
      />
    </div>
  ) : (
    <EmptyState title="Worker 不在了" detail="它可能已经结束。" />
  );

  if (contained) {
    if (!open) return null;
    return (
      <div data-worker-sheet-contained="" className="absolute inset-0 z-30 flex flex-col justify-end">
        <button
          type="button"
          aria-label="关闭 Worker 面板"
          onClick={() => handleOpenChange(false)}
          className="absolute inset-0 bg-scrim motion-scrim"
        />
        <dialog
          open
          aria-modal="true"
          aria-label={showingConversation ? workerTitle : "Worker"}
          className={cn(
            "relative z-10 m-0 flex w-full max-w-none flex-col overflow-hidden rounded-t-xl border-hairline border-b-0 border-border bg-surface-raised p-0 text-text shadow-dialog bevel-card motion-sheet-bottom",
            showingConversation ? "h-11/12" : "max-h-5/6",
          )}
        >
          <div aria-hidden className="flex shrink-0 justify-center pt-2 pb-1">
            <span className="h-1 w-9 rounded-full bg-border-strong" />
          </div>
          {headerBar}
          {showingConversation ? (
            <div className="flex min-h-0 flex-1 flex-col overflow-hidden bg-bg">{conversationBody}</div>
          ) : (
            <div className="min-h-0 flex-1 overflow-y-auto p-4">{listBody}</div>
          )}
        </dialog>
      </div>
    );
  }

  return (
    <OverlaySheet
      open={open}
      onOpenChange={handleOpenChange}
      layout={showingConversation ? "fill" : "scroll"}
      header={headerBar}
    >
      {showingConversation ? (
        <div className="-m-4 flex min-h-0 flex-1 flex-col overflow-hidden bg-bg">{conversationBody}</div>
      ) : (
        listBody
      )}
    </OverlaySheet>
  );
}
