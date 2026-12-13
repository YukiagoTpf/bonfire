import { useEffect, useMemo, useRef, useState } from "react";

import { failedLine, resolutionLine } from "@/model/answered";
import { escalationCard } from "@/model/cards";
import type { QuestionAnswer } from "@/model/choices";
import type { FormValues } from "@/model/formSchema";
import type { NeedRow } from "@/model/home";
import { homeModelOf } from "@/model/homeSnapshot";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { DraftId } from "@/model/messageId";
import { scopesOffered } from "@/model/permission";
import { projectById, sessionById, sessionProjectKey, taskOfSession } from "@/model/selectors";
import { taskSessionTitle } from "@/model/tasks";
import { failureText, MaybeDoneError, type Resolution } from "@/model/transport";
import { interruptedBatchKey } from "@/model/trouble";
import type { HubSnapshot, InteractionView, PermissionScope, SessionView } from "@/model/types";
import { ApprovalCard, ApprovalReceipt } from "@/ui/agent";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { BackIcon, CloseIcon, ComputerIcon, DoneIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { useAnnounce } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";
import { OverlaySheet, OverlaySheetClose, OverlaySheetTitle } from "@/ui/Overlay";

import { boardEntryTitle } from "../../board/boardState";
import { InteractionCard, InteractionDraftProvider, type InteractionDraftStore } from "../../session/InteractionCard";
import { SessionTroubleNotice, TroubleText } from "../../session/TroubleNotice";
import { WorktreeAskCard } from "../../session/WorktreeCard";
import { pendingOf } from "../layoutI/model";
import { NeedMark } from "./HomeMarks";
import { nameOf } from "./names";
import { needRowKey, needRowTitle } from "./RootList";
import { CARD_NOW } from "./useAsks";

/** Hold time for the one-line receipt before advancing to the next decision card (design-system 6, 7.3). */
export const DECISION_RECEIPT_MS = 900;

const EMPTY_NEEDS: readonly NeedRow[] = [];

interface TextDraftEntry {
  questionKey: string;
  text: string;
  ids: DraftId;
}

function isInterruptedTaskLeader(hub: HubSnapshot, session: SessionView | undefined): boolean {
  return Boolean(session && session.role === "leader" && taskOfSession(hub, session)?.state === "interrupted");
}

function permissionHeading(actor: string, tool: string): string {
  const prefix = actor ? `「${actor}」` : "";
  if (tool === "shell") return `${prefix}申请运行命令`;
  if (tool === "edit") return `${prefix}申请修改文件`;
  return `${prefix}申请使用 ${tool}`;
}

function decisionMachineName(hub: HubSnapshot, session: SessionView | undefined): string {
  if (!session) return "";
  if (session.machineId) {
    const m = hub.machines.find((item) => item.id === session.machineId);
    if (m?.name) return m.name;
  }
  return session.machine || session.machineId || "";
}

function resolveInitialQueueKey(
  queue: readonly NeedRow[],
  queueKeys: readonly string[],
  initialKey: string | undefined,
): string | undefined {
  if (!initialKey) return queueKeys[0];
  if (queueKeys.includes(initialKey)) return initialKey;
  const hit = queue.find(
    (row) =>
      row.interactionId === initialKey ||
      `${row.interactionSessionId ?? row.targetSessionId}:${row.interactionId ?? ""}` === initialKey ||
      row.interactionSessionId === initialKey ||
      row.targetSessionId === initialKey,
  );
  return hit ? needRowKey(hit) : queueKeys[0];
}

/** Local answer-tracking key: uses interaction id when present, else includes subtitle so a new question in the same session is never hidden. */
function answeredRowKey(row: Pick<NeedRow, "targetSessionId" | "interactionId" | "kind" | "subtitle">): string {
  return row.interactionId
    ? `${needRowKey(row)}|${row.interactionId}`
    : `${needRowKey(row)}||${row.subtitle ?? ""}`;
}

function findPendingInteraction(hub: HubSnapshot, row: NeedRow, session: SessionView | undefined): InteractionView | undefined {
  if (row.kind === "board" || row.kind === "error" || row.kind === "worktree") return undefined;
  if (row.interactionId) {
    const ownerId = row.interactionSessionId ?? row.targetSessionId;
    for (const turn of hub.details[ownerId]?.turns ?? []) {
      for (const block of turn.blocks) {
        if (block.kind === "interaction" && block.interaction.id === row.interactionId && block.interaction.state === "pending") {
          return block.interaction;
        }
      }
    }
  }
  if (session) {
    const esc = escalationCard(hub, session);
    if (esc && esc.state === "pending") return esc;
    const live = pendingOf(hub, session.id)[0];
    if (live && live.state === "pending") return live;
  }
  return undefined;
}

function createDraftStore(): InteractionDraftStore {
  const questions = new Map<string, { step: number; answers: QuestionAnswer[] }>();
  const permissions = new Map<string, { scope?: PermissionScope; explaining?: boolean; why?: string }>();
  const plans = new Map<string, { rejecting?: boolean; feedback?: string }>();
  const forms = new Map<string, FormValues>();
  return {
    getQuestion: (id) => questions.get(id),
    setQuestion: (id, draft) => {
      questions.set(id, draft);
    },
    getPermission: (id) => permissions.get(id),
    setPermission: (id, draft) => {
      permissions.set(id, draft);
    },
    getPlan: (id) => plans.get(id),
    setPlan: (id, draft) => {
      plans.set(id, draft);
    },
    getForm: (id) => forms.get(id),
    setForm: (id, draft) => {
      forms.set(id, draft);
    },
    clear: (id) => {
      questions.delete(id);
      permissions.delete(id);
      plans.delete(id);
      forms.delete(id);
    },
  };
}

/**
 * Phone & Fold decision sheet (design-system 6, 7.3):
 * - Computes `homeModelOf` only while open (or reuses `rows` shared from parent memo).
 * - One card at a time (`1/N`) across all pending `needYou` items.
 * - Destructive permissions use `ApprovalCard`'s two-step 「核对并允许…」 confirmation.
 * - Keeps resolved cards marked answered locally until the fleet drops them or changes their interaction id.
 * - Preserves per-card drafts across paging and sheet close/reopen.
 */
export function DecisionSheet({
  open,
  initialKey,
  rows: externalRows,
  onOpenChange,
  onOpenSession,
  onOpenBoard,
}: {
  open: boolean;
  initialKey?: string;
  /** Optional precomputed needYou rows shared with RootList to avoid running buildHomeModel twice per hub tick. */
  rows?: readonly NeedRow[];
  onOpenChange: (open: boolean) => void;
  onOpenSession: (sessionId: string) => void;
  onOpenBoard?: (boardId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const announce = useAnnounce();
  const localMachine = useLocalMachine()?.machineId;

  const rawQueue = useMemo<readonly NeedRow[]>(() => {
    if (!open) return EMPTY_NEEDS;
    if (externalRows) return externalRows;
    const model = homeModelOf(hub, { localMachineId: localMachine });
    return [...model.needYou.visible, ...model.needYou.overflow];
  }, [externalRows, hub, localMachine, open]);

  // Track cards answered locally until the fleet drops them or changes their interaction id.
  const [answeredMap, setAnsweredMap] = useState<ReadonlyMap<string, string>>(() => new Map());
  const [prunedQueue, setPrunedQueue] = useState<readonly NeedRow[]>(rawQueue);

  if (open && rawQueue !== prunedQueue) {
    setPrunedQueue(rawQueue);
    if (answeredMap.size > 0) {
      const liveKeys = new Set(rawQueue.map(answeredRowKey));
      let changed = false;
      const next = new Map<string, string>();
      for (const [k, text] of answeredMap) {
        if (liveKeys.has(k)) next.set(k, text);
        else changed = true;
      }
      if (changed) setAnsweredMap(next);
    }
  }

  const queue = useMemo(
    () => rawQueue.filter((row) => !answeredMap.has(answeredRowKey(row))),
    [answeredMap, rawQueue],
  );
  const queueKeys = useMemo(() => queue.map(needRowKey), [queue]);

  // Persistent per-card drafts (survive 1/N paging and sheet close/reopen).
  const [cardDraftStore] = useState(createDraftStore);
  const [textDrafts, setTextDrafts] = useState<ReadonlyMap<string, TextDraftEntry>>(() => new Map());

  const [wasOpen, setWasOpen] = useState(open);
  const [selectedKey, setSelectedKey] = useState<string | undefined>(initialKey);
  const [lastIndex, setLastIndex] = useState(0);
  const [receipt, setReceipt] = useState<{ text: string; index: number; total: number } | null>(null);
  const [replyBusy, setReplyBusy] = useState(false);
  const [replyError, setReplyError] = useState<string | null>(null);
  const [troubleBusy, setTroubleBusy] = useState<"dismiss" | "done" | "abandon" | "resume" | "dismiss-all" | "resume-all" | null>(null);
  const [troubleError, setTroubleError] = useState<string | null>(null);
  const [confirmAbandon, setConfirmAbandon] = useState<{ sessionId: string; key: string } | null>(null);
  const troubleInFlight = useRef(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const clearTimer = () => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  };
  useEffect(() => () => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      const startKey = resolveInitialQueueKey(queue, queueKeys, initialKey);
      const startIdx = startKey ? Math.max(0, queueKeys.indexOf(startKey)) : 0;
      setSelectedKey(startKey);
      setLastIndex(startIdx);
      setReceipt(null);
      setReplyError(null);
      setTroubleError(null);
      setConfirmAbandon(null);
    }
  }

  const currentIndex = useMemo(() => {
    if (queue.length === 0) return -1;
    if (selectedKey) {
      const idx = queueKeys.indexOf(selectedKey);
      if (idx >= 0) return idx;
    }
    return Math.min(lastIndex, queue.length - 1);
  }, [lastIndex, queue.length, queueKeys, selectedKey]);

  const currentRow = currentIndex >= 0 ? queue[currentIndex] : undefined;
  const currentKey = currentRow ? needRowKey(currentRow) : undefined;
  if (confirmAbandon && confirmAbandon.key !== currentKey) {
    setConfirmAbandon(null);
  }
  const session = currentRow && currentRow.kind !== "board" ? sessionById(hub, currentRow.targetSessionId) : undefined;
  const interaction = currentRow ? findPendingInteraction(hub, currentRow, session) : undefined;
  const board = currentRow?.kind === "board" ? hub.boards.find((b) => b.id === currentRow.targetSessionId) : undefined;

  const projectKey = session ? sessionProjectKey(hub, session) : undefined;
  const projectName = (projectKey ? projectById(hub, projectKey)?.name : undefined) ?? session?.project ?? "";
  const matchedTask = session ? taskOfSession(hub, session) : undefined;
  const machineName = decisionMachineName(hub, session);
  const contextTarget = session
    ? session.role === "super"
      ? "Fire Keeper"
      : currentRow?.worker
        ? (matchedTask?.goal || taskSessionTitle(session) || projectName || "其他会话")
        : (matchedTask?.goal || projectName || "其他会话")
    : "";
  const contextLine = [machineName, contextTarget].filter(Boolean).join(" · ");
  const actorTitle = currentRow?.worker?.title || (session ? taskSessionTitle(session) : "");
  const openTargetSessionId = currentRow ? (currentRow.interactionSessionId ?? currentRow.targetSessionId) : undefined;

  const goTo = (nextIndex: number) => {
    if (receipt || nextIndex < 0 || nextIndex >= queue.length) return;
    setReplyError(null);
    setTroubleError(null);
    setConfirmAbandon(null);
    setLastIndex(nextIndex);
    setSelectedKey(queueKeys[nextIndex]);
  };

  const showReceiptThenNext = (text: string, resolvedIndex: number, resolvedTotal: number, resolvedRows: NeedRow | readonly NeedRow[]) => {
    clearTimer();
    const list = Array.isArray(resolvedRows) ? resolvedRows : [resolvedRows];
    const removedKeys = new Set(list.map(answeredRowKey));
    const removedBefore = queue
      .slice(0, resolvedIndex)
      .filter((row) => removedKeys.has(answeredRowKey(row))).length;
    const nextIndex = Math.max(0, resolvedIndex - removedBefore);
    setConfirmAbandon(null);
    setAnsweredMap((prev) => {
      const next = new Map(prev);
      for (const row of list) next.set(answeredRowKey(row), text);
      return next;
    });
    setReceipt({ text, index: resolvedIndex, total: resolvedTotal });
    announce(text);
    timerRef.current = setTimeout(() => {
      timerRef.current = null;
      setReceipt(null);
      setLastIndex(nextIndex);
      setSelectedKey(undefined);
    }, DECISION_RECEIPT_MS);
  };

  const interruptedTask = currentRow?.kind === "error" && session?.trouble?.kind === "interrupted" && isInterruptedTaskLeader(hub, session);
  const batchKey = currentRow?.kind === "error" ? interruptedBatchKey(session?.trouble) : undefined;
  const batchMembers = batchKey
    ? queue
        .map((row) => {
          if (row.kind !== "error") return null;
          const memberSession = sessionById(hub, row.targetSessionId);
          if (!memberSession || interruptedBatchKey(memberSession.trouble) !== batchKey) return null;
          return { row, session: memberSession };
        })
        .filter((entry): entry is { row: NeedRow; session: SessionView } => Boolean(entry))
    : [];
  const dismissableBatchMembers = batchMembers.filter((member) => !isInterruptedTaskLeader(hub, member.session));

  const runInterruptedAction = async (
    kind: "dismiss" | "done" | "abandon" | "resume" | "dismiss-all" | "resume-all",
    expectedSessionId?: string,
  ) => {
    if (troubleInFlight.current) return;
    if (kind === "abandon") {
      if (!expectedSessionId) return;
      const targetSession = sessionById(hub, expectedSessionId);
      const targetIdx = queue.findIndex((row) => row.kind === "error" && row.targetSessionId === expectedSessionId);
      const targetRow = targetIdx >= 0 ? queue[targetIdx] : undefined;
      if (
        !targetSession
        || !targetRow
        || targetSession.trouble?.kind !== "interrupted"
        || !isInterruptedTaskLeader(hub, targetSession)
      ) {
        setConfirmAbandon(null);
        return;
      }
      troubleInFlight.current = true;
      setTroubleBusy("abandon");
      setTroubleError(null);
      try {
        await transport.resolveTrouble(expectedSessionId, "failed");
        showReceiptThenNext("已放弃任务", targetIdx, queue.length, targetRow);
      } catch (cause: unknown) {
        setTroubleError(failureText("没放弃成", cause));
      } finally {
        troubleInFlight.current = false;
        setTroubleBusy(null);
      }
      return;
    }
    if (!currentRow || !session) return;
    const resolvedIndex = currentIndex;
    const resolvedTotal = queue.length;
    const resolvedRow = currentRow;
    const members = kind === "resume-all"
      ? batchMembers
      : kind === "dismiss-all"
        ? dismissableBatchMembers
        : [{ row: resolvedRow, session }];
    if (members.length === 0) return;

    troubleInFlight.current = true;
    setTroubleBusy(kind);
    setTroubleError(null);
    try {
      if (kind === "dismiss" || kind === "done" || kind === "resume") {
        if (kind === "resume") await transport.resumeSession(session.id);
        else if (kind === "done") await transport.resolveTrouble(session.id, "done");
        else await transport.resolveTrouble(session.id);
        const receiptLabel = kind === "resume"
          ? "已恢复会话"
          : kind === "done"
            ? "已标为完成"
            : "知道了";
        showReceiptThenNext(receiptLabel, resolvedIndex, resolvedTotal, resolvedRow);
        return;
      }
      const results = await Promise.allSettled(
        members.map((member) =>
          kind === "resume-all"
            ? transport.resumeSession(member.session.id)
            : transport.resolveTrouble(member.session.id),
        ),
      );
      const succeededRows: NeedRow[] = [];
      let firstFailedRow: NeedRow | undefined;
      let firstError: unknown;
      results.forEach((res, idx) => {
        const item = members[idx];
        if (res.status === "fulfilled") {
          if (item) succeededRows.push(item.row);
        } else if (firstError === undefined) {
          firstError = res.reason;
          firstFailedRow = item?.row;
        }
      });
      if (firstError !== undefined) {
        if (succeededRows.length > 0) {
          const removedKeys = new Set(succeededRows.map(answeredRowKey));
          const removedBefore = queue
            .slice(0, resolvedIndex)
            .filter((row) => removedKeys.has(answeredRowKey(row))).length;
          const nextIndex = Math.max(0, resolvedIndex - removedBefore);
          setAnsweredMap((prev) => {
            const next = new Map(prev);
            const label = kind === "resume-all" ? "已恢复会话" : "知道了";
            for (const row of succeededRows) next.set(answeredRowKey(row), label);
            return next;
          });
          setLastIndex(nextIndex);
          if (removedKeys.has(answeredRowKey(resolvedRow))) {
            setSelectedKey(firstFailedRow ? needRowKey(firstFailedRow) : undefined);
          }
        }
        setTroubleError(failureText(kind === "resume-all" ? "没全部恢复" : "没全部处理成", firstError));
        return;
      }
      showReceiptThenNext(
        kind === "resume-all" ? "已全部恢复" : "已全部标为知道了",
        resolvedIndex,
        resolvedTotal,
        succeededRows,
      );
    } catch (cause: unknown) {
      const prefix = kind === "resume"
        ? "没恢复成"
        : kind === "done"
          ? "没标成完成"
          : "没处理成";
      setTroubleError(failureText(prefix, cause));
    } finally {
      troubleInFlight.current = false;
      setTroubleBusy(null);
    }
  };

  const handleInteractionRespond = async (resolution: Resolution) => {
    if (!currentRow || !interaction) return;
    const ownerSessionId = currentRow.interactionSessionId ?? currentRow.targetSessionId;
    const resolvedIndex = currentIndex;
    const resolvedTotal = queue.length;
    const resolvedRow = currentRow;
    await transport.respond(ownerSessionId, interaction.id, resolution);
    cardDraftStore.clear(interaction.id);
    showReceiptThenNext(resolutionLine(interaction, resolution), resolvedIndex, resolvedTotal, resolvedRow);
  };

  const handleDestructiveRespond = async (resolution: Resolution) => {
    try {
      await handleInteractionRespond(resolution);
    } catch (e) {
      const message = e instanceof MaybeDoneError
        ? e.message
        : failedLine(resolution, e instanceof Error ? e.message : String(e));
      throw new Error(message, { cause: e });
    }
  };

  const questionKey = currentRow ? `${currentKey}|${currentRow.subtitle ?? ""}` : "";
  const textEntry = currentKey ? textDrafts.get(currentKey) : undefined;
  const activeTextDraft = textEntry && textEntry.questionKey === questionKey ? textEntry.text : "";

  const setTextDraft = (next: string) => {
    if (!currentKey) return;
    setTextDrafts((prev) => {
      const existing = prev.get(currentKey);
      const entry: TextDraftEntry =
        existing && existing.questionKey === questionKey ? { ...existing, text: next } : { questionKey, text: next, ids: new DraftId() };
      return new Map(prev).set(currentKey, entry);
    });
  };

  const sendWordsAnswer = async (text: string) => {
    if (!currentRow || !currentKey || !session || replyBusy) return;
    const trimmed = text.trim();
    if (!trimmed) return;
    // Never type words into an agent that now shows a pending card/menu (pitfall guard).
    if ((session.pendingCards ?? 0) > 0 || pendingOf(hub, session.id).length > 0) {
      setReplyError(CARD_NOW);
      return;
    }
    const existing = textDrafts.get(currentKey);
    const ids = existing && existing.questionKey === questionKey ? existing.ids : new DraftId();
    const resolvedIndex = currentIndex;
    const resolvedTotal = queue.length;
    const resolvedRow = currentRow;
    setReplyBusy(true);
    setReplyError(null);
    try {
      await transport.send(session.id, trimmed, undefined, ids.for(trimmed));
      ids.sent();
      setTextDrafts((prev) => {
        const next = new Map(prev);
        next.delete(currentKey);
        return next;
      });
      showReceiptThenNext(`已回答：${trimmed}`, resolvedIndex, resolvedTotal, resolvedRow);
    } catch (cause: unknown) {
      setReplyError(failureText("没发出去", cause));
    } finally {
      setReplyBusy(false);
    }
  };

  const displayIndex = receipt ? receipt.index : currentIndex;
  const displayTotal = receipt ? receipt.total : queue.length;
  // Drop the sheet-header ring when the embedded card already renders its own waiting ring (design-system 4.2, 7.3).
  const cardOwnsMark = Boolean(interaction || currentRow?.kind === "worktree");
  const destructiveAllowScope = interaction?.kind === "permission" && interaction.destructive
    ? (scopesOffered(interaction).find((o) => o.scope === "once")?.scope ?? scopesOffered(interaction)[0]?.scope)
    : undefined;

  return (
    <OverlaySheet
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          clearTimer();
          setReceipt(null);
          setReplyError(null);
          setTroubleError(null);
          setConfirmAbandon(null);
        }
        onOpenChange(next);
      }}
      side="auto"
      layout="scroll"
      header={
        <div className="flex h-12 shrink-0 items-center gap-2 border-b-hairline border-border px-4">
          <OverlaySheetTitle className="shrink-0">
            <span className="text-lg font-medium text-text">待处理</span>
          </OverlaySheetTitle>
          {displayTotal > 0 ? (
            <span data-decision-counter="" className="text-xs text-secondary tabular-nums">
              {`${displayIndex + 1}/${displayTotal}`}
            </span>
          ) : null}
          <div className="flex min-w-0 flex-1 items-center justify-end gap-1">
            {queue.length > 1 && !receipt ? (
              <>
                <IconButton
                  icon={BackIcon}
                  size="sm"
                  variant="ghost"
                  label="上一张"
                  disabled={currentIndex <= 0}
                  onClick={() => goTo(currentIndex - 1)}
                />
                <IconButton
                  icon={ForwardIcon}
                  size="sm"
                  variant="ghost"
                  label="下一张"
                  disabled={currentIndex >= queue.length - 1}
                  onClick={() => goTo(currentIndex + 1)}
                />
              </>
            ) : null}
            <OverlaySheetClose
              render={<IconButton icon={CloseIcon} label="关闭待处理面板" size="sm" shape="round" variant="ghost" noTooltip />}
            />
          </div>
        </div>
      }
    >
      {open ? (
        <InteractionDraftProvider store={cardDraftStore}>
          {troubleError ? (
            <div data-decision-trouble-error="" className="mb-3">
              <Notice tone="error" onDismiss={() => setTroubleError(null)}>
                {troubleError}
              </Notice>
            </div>
          ) : null}
          {receipt ? (
            <div data-decision-receipt="" className="px-1 py-2">
              <ApprovalReceipt text={receipt.text} fresh />
            </div>
          ) : currentRow?.kind === "board" ? (
            <div key={currentKey} data-decision-card={currentRow.targetSessionId} className="motion-appear flex flex-col gap-3">
              <div className="flex items-center gap-2 px-1">
                <NeedMark kind="board" />
                <div className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-sm font-medium text-text">
                    {board ? boardEntryTitle(board) : needRowTitle(hub, currentRow, undefined)}
                  </span>
                  <span className="truncate text-xs text-secondary">看板审批</span>
                </div>
              </div>
              <Card padding="sm">
                <div className="flex flex-col gap-3">
                  <p className="text-sm text-secondary">{currentRow.subtitle ?? "看板里有待审批项"}</p>
                  {onOpenBoard ? (
                    <div className="flex justify-end">
                      <Button
                        size="sm"
                        variant="secondary"
                        onClick={() => {
                          onOpenChange(false);
                          onOpenBoard(currentRow.targetSessionId);
                        }}
                      >
                        打开看板
                      </Button>
                    </div>
                  ) : null}
                </div>
              </Card>
            </div>
          ) : currentRow && session ? (
            <div key={currentKey} data-decision-card={currentRow.targetSessionId} className="motion-appear flex flex-col gap-3">
              <div className="flex items-center gap-2 px-1">
                {cardOwnsMark ? null : <NeedMark kind={currentRow.kind} />}
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  {contextLine ? (
                    <span data-decision-context="" className="flex min-w-0 items-center gap-1 text-xs text-tertiary">
                      <ComputerIcon aria-hidden className="size-3 shrink-0" />
                      <span className="truncate">{contextLine}</span>
                    </span>
                  ) : null}
                  {!interaction ? (
                    <span className="truncate text-sm font-medium text-text">{actorTitle || nameOf(session)}</span>
                  ) : null}
                </div>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => {
                    onOpenChange(false);
                    if (openTargetSessionId) onOpenSession(openTargetSessionId);
                  }}
                >
                  看对话
                </Button>
              </div>

              {interaction?.kind === "permission" && interaction.destructive ? (
                <ApprovalCard
                  key={interaction.id}
                  variant="destructive"
                  title={permissionHeading(actorTitle, interaction.tool)}
                  subtitle={interaction.reason}
                  command={interaction.summary}
                  reason={interaction.destructiveReason}
                  bare
                  holdMs={0}
                  onAllow={destructiveAllowScope ? () => handleDestructiveRespond({ kind: "permission", allow: true, scope: destructiveAllowScope }) : undefined}
                  onDeny={() => handleDestructiveRespond({ kind: "permission", allow: false })}
                  onHandBack={interaction.canHandBack ? () => handleDestructiveRespond({ kind: "handBack" }) : undefined}
                />
              ) : interaction ? (
                <InteractionCard
                  interaction={interaction}
                  header={
                    interaction.kind === "permission"
                      ? { title: permissionHeading(actorTitle, interaction.tool) }
                      : undefined
                  }
                  onRespond={handleInteractionRespond}
                />
              ) : currentRow.kind === "worktree" ? (
                <WorktreeAskCard session={session} />
              ) : currentRow.kind === "error" && session.trouble?.kind === "interrupted" ? (
                <Card padding="sm">
                  <div data-decision-interrupted={session.id} className="flex flex-col gap-3">
                    <div className="flex flex-col gap-1">
                      <p className="text-sm text-text">
                        <TroubleText trouble={session.trouble} />
                      </p>
                      {batchMembers.length > 1 ? (
                        <p className="text-xs text-secondary tabular-nums">
                          {`同批 herdr 重启共 ${batchMembers.length} 个中断会话`}
                        </p>
                      ) : null}
                    </div>
                    <div className="flex flex-wrap items-center justify-end gap-2">
                      {interruptedTask ? (
                        <>
                          <Button
                            size="sm"
                            variant="secondary"
                            busy={troubleBusy === "abandon"}
                            disabled={troubleBusy !== null}
                            onClick={() => {
                              if (!troubleInFlight.current && currentKey) {
                                setConfirmAbandon({ sessionId: session.id, key: currentKey });
                              }
                            }}
                          >
                            放弃
                          </Button>
                          <Button
                            size="sm"
                            variant="secondary"
                            busy={troubleBusy === "done"}
                            disabled={troubleBusy !== null}
                            onClick={() => void runInterruptedAction("done")}
                          >
                            标为完成
                          </Button>
                        </>
                      ) : (
                        <Button
                          size="sm"
                          variant="secondary"
                          busy={troubleBusy === "dismiss"}
                          disabled={troubleBusy !== null}
                          onClick={() => void runInterruptedAction("dismiss")}
                        >
                          知道了
                        </Button>
                      )}
                      <Button
                        size="sm"
                        variant="outline"
                        busy={troubleBusy === "resume"}
                        disabled={troubleBusy !== null}
                        onClick={() => void runInterruptedAction("resume")}
                      >
                        恢复会话
                      </Button>
                    </div>
                    {batchMembers.length > 1 ? (
                      <div className="flex flex-wrap items-center justify-end gap-2 border-t-hairline border-border pt-2">
                        {dismissableBatchMembers.length > 1 ? (
                          <Button
                            size="sm"
                            variant="ghost"
                            busy={troubleBusy === "dismiss-all"}
                            disabled={troubleBusy !== null}
                            onClick={() => void runInterruptedAction("dismiss-all")}
                          >
                            都知道了
                          </Button>
                        ) : null}
                        <Button
                          size="sm"
                          variant="ghost"
                          busy={troubleBusy === "resume-all"}
                          disabled={troubleBusy !== null}
                          onClick={() => void runInterruptedAction("resume-all")}
                        >
                          全部恢复
                        </Button>
                      </div>
                    ) : null}
                    <ConfirmDialog
                      open={Boolean(
                        confirmAbandon
                        && confirmAbandon.sessionId === session.id
                        && confirmAbandon.key === currentKey
                        && interruptedTask,
                      )}
                      onOpenChange={(next) => {
                        if (!next) setConfirmAbandon(null);
                      }}
                      title="放弃这个任务？"
                      description="任务会标为失败并移出「待处理」。对话记录还在。"
                      confirmLabel="放弃"
                      onConfirm={async () => {
                        const targetId = confirmAbandon?.sessionId;
                        if (!targetId) return;
                        await runInterruptedAction("abandon", targetId);
                      }}
                    />
                  </div>
                </Card>
              ) : currentRow.kind === "error" && session.trouble ? (
                <SessionTroubleNotice session={session} />
              ) : currentRow.kind === "error" ? (
                <Card padding="sm">
                  <div className="flex flex-col gap-3">
                    <p className="text-sm text-text">{currentRow.subtitle ?? "会话需要处理"}</p>
                    <div className="flex justify-end">
                      <Button
                        size="sm"
                        variant="secondary"
                        onClick={() => {
                          onOpenChange(false);
                          onOpenSession(currentRow.targetSessionId);
                        }}
                      >
                        去会话处理
                      </Button>
                    </div>
                  </div>
                </Card>
              ) : (
                <Card padding="sm">
                  <div className="flex flex-col gap-3">
                    <p className="text-base text-text">{currentRow.subtitle ?? session.escalation?.text ?? session.brief?.ask ?? "待回答"}</p>
                    {session.escalation?.options?.length ? (
                      <div className="flex flex-wrap gap-2">
                        {session.escalation.options.map((opt) => (
                          <Button
                            key={opt}
                            size="sm"
                            variant="outline"
                            disabled={replyBusy || !hub.hub.connected}
                            onClick={() => void sendWordsAnswer(opt)}
                          >
                            {opt}
                          </Button>
                        ))}
                      </div>
                    ) : null}
                    <LineInput
                      value={activeTextDraft}
                      onChange={(next) => {
                        setTextDraft(next);
                        if (replyError) setReplyError(null);
                      }}
                      clearOnSend={false}
                      placeholder="写一句回复…"
                      sendLabel="发送回复"
                      onSend={(text) => {
                        void sendWordsAnswer(text);
                      }}
                    />
                    {replyError ? (
                      <Notice tone="error" onDismiss={() => setReplyError(null)}>
                        {replyError}
                      </Notice>
                    ) : null}
                  </div>
                </Card>
              )}
            </div>
          ) : (
            <div data-decision-empty="" className="flex flex-col items-center justify-center gap-2 py-8 text-sm text-secondary">
              <span className="motion-pop inline-flex">
                <DoneIcon aria-hidden className="size-5 text-ink" />
              </span>
              <span>全部处理完毕</span>
            </div>
          )}
          {queue.length > 1 && !receipt ? (
            <div data-decision-pager="" aria-label="待处理翻页" className="mt-3 flex items-center justify-center gap-1.5">
              {queue.map((row, idx) => {
                const active = idx === currentIndex;
                return (
                  <button
                    key={needRowKey(row)}
                    type="button"
                    aria-label={`第 ${idx + 1} 张，共 ${queue.length} 张`}
                    aria-current={active ? "true" : undefined}
                    onClick={() => goTo(idx)}
                    className={cn(
                      "size-2 cursor-pointer rounded-full outline-none transition-colors duration-fast focus-visible:ring-2 focus-visible:ring-focus/45",
                      active ? "bg-text" : "bg-border-strong hover:bg-secondary",
                    )}
                  />
                );
              })}
            </div>
          ) : null}
        </InteractionDraftProvider>
      ) : null}
    </OverlaySheet>
  );
}
