import { useEffect, useMemo, useRef, useState } from "react";

import { resolutionLine } from "@/model/answered";
import { escalationCard } from "@/model/cards";
import type { QuestionAnswer } from "@/model/choices";
import type { NeedRow } from "@/model/home";
import { homeModelOf } from "@/model/homeSnapshot";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { DraftId } from "@/model/messageId";
import { projectById, sessionById, sessionProjectKey } from "@/model/selectors";
import { failureText, type Resolution } from "@/model/transport";
import type { HubSnapshot, InteractionView, PermissionScope, SessionView } from "@/model/types";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { BackIcon, CloseIcon, DoneIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { useAnnounce } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";
import { OverlaySheet, OverlaySheetClose, OverlaySheetTitle } from "@/ui/Overlay";

import { InteractionCard, InteractionDraftProvider, type InteractionDraftStore } from "../../session/InteractionCard";
import { SessionTroubleNotice } from "../../session/TroubleNotice";
import { WorktreeAskCard } from "../../session/WorktreeCard";
import { pendingOf } from "../layoutI/model";
import { NeedMark } from "./HomeMarks";
import { nameOf } from "./names";
import { needRowKey } from "./RootList";
import { CARD_NOW } from "./useAsks";

/** Hold time for the one-line receipt before advancing to the next decision card (design-system 6, 7.3). */
export const DECISION_RECEIPT_MS = 900;

interface TextDraftEntry {
  questionKey: string;
  text: string;
  ids: DraftId;
}

function findPendingInteraction(hub: HubSnapshot, row: NeedRow, session: SessionView | undefined): InteractionView | undefined {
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
    clear: (id) => {
      questions.delete(id);
      permissions.delete(id);
      plans.delete(id);
    },
  };
}

/**
 * Phone & Fold decision sheet (design-system 7.3):
 * - One card at a time (`1/N`) across all pending `needYou` items from `buildHomeModel`.
 * - Reuses `InteractionCard`, `WorktreeAskCard`, and `SessionTroubleNotice`.
 * - Shows a one-line receipt after each decision, then advances to the next card.
 * - Preserves per-card drafts across paging and sheet close/reopen.
 * - Drag-to-dismiss bottom sheet on narrow widths (OverlaySheet).
 */
export function DecisionSheet({
  open,
  initialKey,
  onOpenChange,
  onOpenSession,
}: {
  open: boolean;
  initialKey?: string;
  onOpenChange: (open: boolean) => void;
  onOpenSession: (sessionId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const announce = useAnnounce();
  const localMachine = useLocalMachine()?.machineId;

  const model = useMemo(() => homeModelOf(hub, { localMachineId: localMachine }), [hub, localMachine]);
  const queue = useMemo(
    () => [...model.needYou.visible, ...model.needYou.overflow],
    [model.needYou.visible, model.needYou.overflow],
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
      const startKey = initialKey && queueKeys.includes(initialKey) ? initialKey : queueKeys[0];
      const startIdx = startKey ? Math.max(0, queueKeys.indexOf(startKey)) : 0;
      setSelectedKey(startKey);
      setLastIndex(startIdx);
      setReceipt(null);
      setReplyError(null);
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
  const session = currentRow ? sessionById(hub, currentRow.targetSessionId) : undefined;
  const interaction = currentRow ? findPendingInteraction(hub, currentRow, session) : undefined;

  const projectKey = session ? sessionProjectKey(hub, session) : undefined;
  const projectName = (projectKey ? projectById(hub, projectKey)?.name : undefined) ?? session?.project ?? "";
  const whereLabel = session
    ? session.role === "super"
      ? ""
      : projectName || "独行"
    : "";

  const goTo = (nextIndex: number) => {
    if (receipt || nextIndex < 0 || nextIndex >= queue.length) return;
    setReplyError(null);
    setLastIndex(nextIndex);
    setSelectedKey(queueKeys[nextIndex]);
  };

  const showReceiptThenNext = (text: string, resolvedIndex: number, resolvedTotal: number) => {
    clearTimer();
    setReceipt({ text, index: resolvedIndex, total: resolvedTotal });
    announce(text);
    timerRef.current = setTimeout(() => {
      timerRef.current = null;
      setReceipt(null);
      setLastIndex(resolvedIndex);
      setSelectedKey(undefined);
    }, DECISION_RECEIPT_MS);
  };

  const handleInteractionRespond = async (resolution: Resolution) => {
    if (!currentRow || !interaction) return;
    const ownerSessionId = currentRow.interactionSessionId ?? currentRow.targetSessionId;
    const resolvedIndex = currentIndex;
    const resolvedTotal = queue.length;
    await transport.respond(ownerSessionId, interaction.id, resolution);
    cardDraftStore.clear(interaction.id);
    showReceiptThenNext(resolutionLine(interaction, resolution), resolvedIndex, resolvedTotal);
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
      showReceiptThenNext(`已回答：${trimmed}`, resolvedIndex, resolvedTotal);
    } catch (cause: unknown) {
      setReplyError(failureText("没发出去", cause));
    } finally {
      setReplyBusy(false);
    }
  };

  const displayIndex = receipt ? receipt.index : currentIndex;
  const displayTotal = receipt ? receipt.total : queue.length;

  return (
    <OverlaySheet
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          clearTimer();
          setReceipt(null);
          setReplyError(null);
        }
        onOpenChange(next);
      }}
      side="auto"
      layout="scroll"
      header={
        <div className="flex h-12 shrink-0 items-center gap-2 border-b-hairline border-border px-4">
          <span className="shrink-0 text-lg font-medium text-text">
            <OverlaySheetTitle>决定</OverlaySheetTitle>
          </span>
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
              render={<IconButton icon={CloseIcon} label="关闭决定面板" size="sm" shape="round" variant="ghost" noTooltip />}
            />
          </div>
        </div>
      }
    >
      {open ? (
        <InteractionDraftProvider store={cardDraftStore}>
          {receipt ? (
            <div
              data-decision-receipt=""
              className="motion-appear flex min-h-ctl-lg items-center gap-2 rounded-lg bg-surface-sunken px-4 py-3 text-sm text-text"
            >
              <span className="motion-pop inline-flex shrink-0">
                <DoneIcon aria-hidden className="size-4 text-ink" />
              </span>
              <span className="min-w-0 flex-1 truncate">{receipt.text}</span>
            </div>
          ) : currentRow && session ? (
            <div key={currentKey} data-decision-card={currentRow.targetSessionId} className="motion-appear flex flex-col gap-3">
              <div className="flex items-center gap-2 px-1">
                <NeedMark kind={currentRow.kind} />
                <div className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-sm font-medium text-text">{nameOf(session)}</span>
                  {whereLabel || currentRow.worker ? (
                    <span className="truncate text-xs text-secondary">
                      {[whereLabel, currentRow.worker ? `来自 Worker ${currentRow.worker.title}` : ""].filter(Boolean).join(" · ")}
                    </span>
                  ) : null}
                </div>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => {
                    onOpenChange(false);
                    onOpenSession(currentRow.targetSessionId);
                  }}
                >
                  打开会话
                </Button>
              </div>

              {interaction ? (
                <InteractionCard interaction={interaction} onRespond={handleInteractionRespond} />
              ) : currentRow.kind === "worktree" ? (
                <WorktreeAskCard session={session} />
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
                    <p className="text-base text-text">{currentRow.subtitle ?? session.escalation?.text ?? session.brief?.ask ?? "要你回答"}</p>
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
        </InteractionDraftProvider>
      ) : null}
    </OverlaySheet>
  );
}
