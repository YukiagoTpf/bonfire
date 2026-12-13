import { useEffect, useMemo, useRef, useState } from "react";

import { resolutionLine } from "@/model/answered";
import type { QuestionAnswer } from "@/model/choices";
import { hubCommandErrorCards, retryCommandPrompt, type CommandErrorCardModel } from "@/model/errorCard";
import { clock } from "@/model/format";
import type { FormValues } from "@/model/formSchema";
import { useHub, useTransport } from "@/model/hub";
import { useNames } from "@/model/names";
import { failureText, type Resolution } from "@/model/transport";
import type { PermissionScope, SessionView as Session } from "@/model/types";
import { permissionToolWords } from "@/model/words";
import {
  APPROVAL_HOLD_MS,
  ApprovalCard,
  ApprovalReceipt,
  StatusMark,
} from "@/ui/agent";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { BackIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { useAnnounce } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";

import {
  InteractionCard,
  InteractionDraftProvider,
  type InteractionDraftStore,
} from "../../session/InteractionCard";
import { useTerminalActions } from "../../terminal/TerminalOverlay";
import { nameOf } from "../layoutH/names";
import { pendingOf, workerAsks, type PendingInteraction } from "./model";

function createDockDraftStore(): InteractionDraftStore {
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

type Item =
  | { kind: "own"; key: string; interaction: PendingInteraction }
  | { kind: "worker"; key: string; worker: Session; interaction: PendingInteraction }
  | { kind: "message"; key: string };

type DockItem = Item | { kind: "error"; key: string; card: CommandErrorCardModel };

function escapeAttrValue(value: string): string {
  if (typeof CSS !== "undefined" && typeof CSS.escape === "function") return CSS.escape(value);
  return value.replace(/["\\]/gu, "\\$&");
}

/** Finds the session scroller paired with this PinnedAsk dock without crossing into sibling panes. */
function findPairedScroller(node: HTMLElement | null): HTMLElement | null {
  let cur: HTMLElement | null = node?.parentElement ?? null;
  while (cur) {
    const prev = cur.previousElementSibling;
    if (prev instanceof HTMLElement && prev.hasAttribute("data-session-scroller")) return prev;
    const inside = cur.querySelector<HTMLElement>("[data-session-scroller]");
    if (inside) return inside;
    cur = cur.parentElement;
  }
  return null;
}

/** What a Leader (or a solo session) has to ask, for the card above its input: its own cards, its Workers', a question sent as words. */
export function pinnedItems(hub: ReturnType<typeof useHub>, session: Session): Item[] {
  if (session.ended) return [];
  const own = pendingOf(hub, session.id).map((interaction) => ({ kind: "own" as const, key: `own:${interaction.id}`, interaction }));
  const workers = workerAsks(hub, session).map(({ worker, interaction }) => ({ kind: "worker" as const, key: `w:${worker.id}:${interaction.id}`, worker, interaction }));
  // When an escalated card's details are not loaded yet (e.g. an unwatched Worker), keep the escalation text visible.
  const escalatedCardId = session.escalation?.card?.interactionId;
  const escalatedCardLoaded = Boolean(
    escalatedCardId &&
      (own.some((i) => i.interaction.id === escalatedCardId) ||
        workers.some((i) => i.interaction.id === escalatedCardId)),
  );
  // Keyed by the question itself: a new one while the Leader stays waiting starts fresh, not on 「已回答：<the old answer>」.
  const asked = session.escalation ? `${session.escalation.at}:${session.escalation.text}` : `brief:${session.brief?.ask ?? ""}`;
  const message: Item[] =
    session.attention === "waiting" && !escalatedCardLoaded && (session.escalation || session.brief?.ask)
      ? [{ kind: "message", key: `message:${asked}` }]
      : [];
  return [...own, ...workers, ...message];
}

function itemInteractionId(item: DockItem): string | undefined {
  return item.kind === "own" || item.kind === "worker" ? item.interaction.id : undefined;
}

/** If the hub accepts an answer but leaves the card pending this long, unhide it with a waiting note. */
export const ANSWER_STALE_MS = 30_000;

function sameKeys(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

interface DockNav {
  keys: readonly string[];
  activeKey: string | null;
  pageDir: "none" | "next" | "prev";
  announcement: { seq: number; text: string } | null;
}

/**
 * Card zone pinned above the composer (design-system 6, 7.2):
 * - Capped at half the viewport (`max-h-dock`, 50 dvh) with eased scroll fade.
 * - Keyed by interaction id so cards never silently swap under the user when another arrives or leaves.
 * - Answered cards stay locally answered until the hub drops them, hold a one-line `ApprovalReceipt`,
 *   show any newly arrived card right away during the hold, and move focus to the next card or composer on settle.
 */
export function PinnedAsk({
  session,
  openWorkerId,
  onOpenWorker,
  onFocusWorker,
  onOpenTerminal,
  onReceiptSettled,
  className,
}: {
  session: Session;
  /** Worker currently open in the right panel: Leader collapses that Worker's card to a 1-line pointer (layout 13.5). */
  openWorkerId?: string;
  onOpenWorker: (workerId: string) => void;
  /** Focuses the already-open Worker right panel when clicking the 1-line pointer. */
  onFocusWorker?: () => void;
  onOpenTerminal?: () => void;
  /** Called when a receipt finishes holding and no cards remain, so the caller can move focus to the composer. */
  onReceiptSettled?: () => void;
  className?: string;
}) {
  const hub = useHub();
  const transport = useTransport();
  const names = useNames();
  const announce = useAnnounce();
  const rawItems = pinnedItems(hub, session);
  const rawErrorCards = hubCommandErrorCards(hub, session, {
    openWorkerId,
    canSend: hub.hub.connected && hub.hub.role !== "readonly",
  });
  const [draftStore] = useState(createDockDraftStore);
  const [answeredIds, setAnsweredIds] = useState<ReadonlySet<string>>(() => new Set());
  const [slowConfirmIds, setSlowConfirmIds] = useState<ReadonlySet<string>>(() => new Set());
  const [dismissedErrorKeys, setDismissedErrorKeys] = useState<ReadonlySet<string>>(() => new Set());
  const [receipt, setReceipt] = useState<{
    text: string;
    time: string;
    key: string;
    answeredKey: string;
    resumeKey: string | null;
    knownKeys: ReadonlySet<string>;
  } | null>(null);
  const [nav, setNav] = useState<DockNav>({ keys: [], activeKey: null, pageDir: "none", announcement: null });
  const receiptTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const staleTimersRef = useRef(new Map<string, ReturnType<typeof setTimeout>>());
  const dockRef = useRef<HTMLDivElement | null>(null);
  const pendingFocusRef = useRef(false);

  // Prune locally answered and slow-confirm ids during render once the hub snapshot drops them.
  if (answeredIds.size > 0 || slowConfirmIds.size > 0) {
    const liveIds = new Set<string>();
    for (const it of rawItems) {
      const id = itemInteractionId(it);
      if (id) liveIds.add(id);
    }
    let staleAnswered = false;
    for (const id of answeredIds) {
      if (!liveIds.has(id)) {
        staleAnswered = true;
        break;
      }
    }
    if (staleAnswered) {
      const pruned = new Set<string>();
      for (const id of answeredIds) {
        if (liveIds.has(id)) pruned.add(id);
      }
      setAnsweredIds(pruned);
    }
    let staleSlow = false;
    for (const id of slowConfirmIds) {
      if (!liveIds.has(id)) {
        staleSlow = true;
        break;
      }
    }
    if (staleSlow) {
      const pruned = new Set<string>();
      for (const id of slowConfirmIds) {
        if (liveIds.has(id)) pruned.add(id);
      }
      setSlowConfirmIds(pruned);
    }
  }
  if (dismissedErrorKeys.size > 0) {
    const liveErrorKeys = new Set(rawErrorCards.map((c) => c.key));
    let staleDismissed = false;
    for (const key of dismissedErrorKeys) {
      if (!liveErrorKeys.has(key)) {
        staleDismissed = true;
        break;
      }
    }
    if (staleDismissed) {
      const pruned = new Set<string>();
      for (const key of dismissedErrorKeys) {
        if (liveErrorKeys.has(key)) pruned.add(key);
      }
      setDismissedErrorKeys(pruned);
    }
  }

  // Priority in the card zone (design-system 4.3): command errors surface ahead of pending asks.
  const items = useMemo<DockItem[]>(
    () => [
      ...rawErrorCards
        .filter((card) => !dismissedErrorKeys.has(card.key))
        .map<DockItem>((card) => ({ kind: "error", key: `err:${card.key}`, card })),
      ...rawItems.filter((it) => {
        const id = itemInteractionId(it);
        return !id || !answeredIds.has(id);
      }),
    ],
    [rawErrorCards, dismissedErrorKeys, rawItems, answeredIds],
  );

  // During a receipt hold, surface any brand-new card that arrived after answering; hide cards that were already waiting.
  const displayItems = useMemo(() => {
    if (!receipt) return items;
    return items.filter((it) => !receipt.knownKeys.has(it.key));
  }, [items, receipt]);

  const displayKeys = displayItems.map((it) => it.key);

  // Reconcile activeKey by interaction key during render so cards never silently swap under the user.
  // While holding a receipt with no new arrival, keep nav intact so resuming after the hold lands on `resumeKey` (not index 0).
  const holdingQuietly = receipt !== null && displayKeys.length === 0;
  const activeMissing = !holdingQuietly && nav.activeKey !== null && !displayKeys.includes(nav.activeKey);
  const needsInit = !holdingQuietly && nav.activeKey === null && displayKeys.length > 0;
  if (!holdingQuietly && (!sameKeys(nav.keys, displayKeys) || activeMissing || needsInit)) {
    let nextActiveKey = nav.activeKey;
    let nextPageDir = nav.pageDir;
    let nextAnnouncement = nav.announcement;

    if (activeMissing) {
      const oldIdx = nav.keys.indexOf(nav.activeKey!);
      const fallbackIdx = oldIdx >= 0 ? Math.min(oldIdx, Math.max(0, displayKeys.length - 1)) : 0;
      nextActiveKey = displayKeys[fallbackIdx] ?? null;
      const wasLocalAnswer = receipt !== null && receipt.answeredKey === nav.activeKey;
      if (!wasLocalAnswer && !receipt) {
        nextPageDir = "next";
        nextAnnouncement = {
          seq: (nav.announcement?.seq ?? 0) + 1,
          text: displayKeys.length > 0 ? "当前卡片已处理，已切到下一件" : "当前卡片已处理",
        };
      }
    } else if (needsInit) {
      nextActiveKey = displayKeys[0] ?? null;
    }

    setNav({
      keys: displayKeys,
      activeKey: nextActiveKey,
      pageDir: nextPageDir,
      announcement: nextAnnouncement,
    });
  }

  const at = (() => {
    if (displayItems.length === 0) return 0;
    if (nav.activeKey !== null) {
      const idx = displayItems.findIndex((it) => it.key === nav.activeKey);
      if (idx >= 0) return idx;
    }
    return 0;
  })();

  const item = displayItems[at];
  const terminal = useTerminalActions(item?.kind === "worker" ? item.worker : session, () => {});
  const openTerminal = onOpenTerminal ?? terminal.open;

  // Clear stale-confirm timers once the hub drops an answered id.
  useEffect(() => {
    for (const [id, timer] of staleTimersRef.current) {
      if (!answeredIds.has(id)) {
        clearTimeout(timer);
        staleTimersRef.current.delete(id);
      }
    }
  }, [answeredIds]);

  useEffect(() => {
    const staleTimers = staleTimersRef.current;
    return () => {
      if (receiptTimer.current !== null) clearTimeout(receiptTimer.current);
      for (const timer of staleTimers.values()) clearTimeout(timer);
      staleTimers.clear();
    };
  }, []);

  // Announce external card disappearance via aria-live.
  const announcedSeqRef = useRef(0);
  useEffect(() => {
    if (!nav.announcement || nav.announcement.seq === announcedSeqRef.current) return;
    announcedSeqRef.current = nav.announcement.seq;
    announce(nav.announcement.text);
  }, [announce, nav.announcement]);

  // Move focus after a receipt finishes holding:
  // - On coarse pointers (phones/tablets): focus the next card's heading (tabIndex -1) or nowhere, never the composer (avoids popping the on-screen keyboard).
  // - On fine pointers (desktop): focus the next card's first interactive control, or return focus to the composer when no cards remain.
  useEffect(() => {
    if (!pendingFocusRef.current || receipt !== null) return;
    pendingFocusRef.current = false;
    const active = document.activeElement;
    const safeToMove =
      !active || active === document.body || active === document.documentElement || Boolean(dockRef.current?.contains(active));
    if (!safeToMove) return;
    const coarse =
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(pointer: coarse)").matches;
    if (displayItems.length > 0) {
      const heading = dockRef.current?.querySelector<HTMLElement>("[data-card-heading]");
      if (coarse) {
        heading?.focus({ preventScroll: true });
      } else {
        const focusable = dockRef.current?.querySelector<HTMLElement>(
          'button:not(:disabled), input:not(:disabled), textarea:not(:disabled), [role="radio"]:not([aria-disabled="true"]), [tabindex="0"]',
        );
        (focusable ?? heading)?.focus({ preventScroll: true });
      }
    } else if (!coarse) {
      onReceiptSettled?.();
    }
  }, [displayItems.length, onReceiptSettled, receipt]);

  const showReceiptHold = (
    text: string,
    key: string,
    answeredKey: string,
    resumeKey: string | null,
    knownKeys: ReadonlySet<string>,
  ) => {
    if (receiptTimer.current !== null) clearTimeout(receiptTimer.current);
    setReceipt({ text, time: clock(Date.now()), key, answeredKey, resumeKey, knownKeys });
    receiptTimer.current = setTimeout(() => {
      receiptTimer.current = null;
      pendingFocusRef.current = true;
      setReceipt(null);
      setNav((prev) => ({
        ...prev,
        // Preserve a newly arrived card if one appeared during the hold; otherwise advance to the neighbor after the answered card.
        activeKey: prev.activeKey && !knownKeys.has(prev.activeKey) ? prev.activeKey : resumeKey,
        pageDir: "next",
      }));
    }, APPROVAL_HOLD_MS);
  };

  if (!receipt && (displayItems.length === 0 || !item)) return null;

  const stepTo = (next: number) => {
    const clamped = Math.max(0, Math.min(displayItems.length - 1, next));
    if (clamped === at) return;
    const targetKey = displayItems[clamped]?.key ?? null;
    setNav((prev) => ({
      ...prev,
      activeKey: targetKey,
      pageDir: clamped > at ? "next" : "prev",
    }));
  };

  const handleRespond = async (
    targetSessionId: string,
    interaction: PendingInteraction,
    resolution: Resolution,
    itemKey: string,
  ) => {
    const knownKeys = new Set(items.map((it) => it.key));
    const answeredIdx = items.findIndex((it) => it.key === itemKey);
    const remaining = items.filter((it) => it.key !== itemKey);
    const resumeKey =
      answeredIdx >= 0 && remaining.length > 0
        ? (remaining[Math.min(answeredIdx, remaining.length - 1)]?.key ?? null)
        : (remaining[0]?.key ?? null);
    await transport.respond(targetSessionId, interaction.id, resolution);
    draftStore.clear(interaction.id);
    setSlowConfirmIds((prev) => {
      if (!prev.has(interaction.id)) return prev;
      const next = new Set(prev);
      next.delete(interaction.id);
      return next;
    });
    setAnsweredIds((prev) => {
      const next = new Set(prev);
      next.add(interaction.id);
      return next;
    });
    const prevTimer = staleTimersRef.current.get(interaction.id);
    if (prevTimer !== undefined) clearTimeout(prevTimer);
    staleTimersRef.current.set(
      interaction.id,
      setTimeout(() => {
        staleTimersRef.current.delete(interaction.id);
        setAnsweredIds((prev) => {
          if (!prev.has(interaction.id)) return prev;
          const next = new Set(prev);
          next.delete(interaction.id);
          return next;
        });
        setSlowConfirmIds((prev) => {
          const next = new Set(prev);
          next.add(interaction.id);
          return next;
        });
      }, ANSWER_STALE_MS),
    );
    // Hold a one-line receipt in the card zone before sliding to the next card or settling away.
    showReceiptHold(resolutionLine(interaction, resolution), `${interaction.id}:${Date.now()}`, itemKey, resumeKey, knownKeys);
  };

  const handleInspectError = (card: CommandErrorCardModel) => {
    if (card.fromWorker) {
      onOpenWorker(card.sourceSessionId);
      return;
    }
    const scroller = findPairedScroller(dockRef.current);
    if (!scroller) return;
    const exact = scroller.querySelector<HTMLElement>(`[data-tool-call-id="${escapeAttrValue(card.callId)}"]`);
    const fallbackList = scroller.querySelectorAll<HTMLElement>('[data-trail-row="error"]');
    const target = exact ?? fallbackList[fallbackList.length - 1] ?? null;
    if (!target) return;
    const reduced =
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    target.scrollIntoView?.({ behavior: reduced ? "auto" : "smooth", block: "center" });
  };

  const handleRetryError = async (card: CommandErrorCardModel, itemKey: string) => {
    const targetSessionId = card.retryTargetSessionId;
    if (!targetSessionId) return;
    const knownKeys = new Set(items.map((it) => it.key));
    const answeredIdx = items.findIndex((it) => it.key === itemKey);
    const remaining = items.filter((it) => it.key !== itemKey);
    const resumeKey =
      answeredIdx >= 0 && remaining.length > 0
        ? (remaining[Math.min(answeredIdx, remaining.length - 1)]?.key ?? null)
        : (remaining[0]?.key ?? null);
    try {
      await transport.send(targetSessionId, retryCommandPrompt(card));
    } catch (e) {
      throw new Error(failureText("没重试成", e), { cause: e });
    }
    setDismissedErrorKeys((prev) => {
      const next = new Set(prev);
      next.add(card.key);
      return next;
    });
    const receiptText = card.retryReceipt ?? `已重试：${card.command}`;
    announce(receiptText);
    showReceiptHold(receiptText, `err:${card.key}:${Date.now()}`, itemKey, resumeKey, knownKeys);
  };

  const receiptNode = receipt ? (
    <section data-pinned-ask="receipt" aria-label={`${nameOf(session)}处理结果`} className="px-1 py-1.5">
      <ApprovalReceipt key={receipt.key} text={receipt.text} time={receipt.time} fresh />
    </section>
  ) : null;

  if (!item) {
    return (
      <div ref={dockRef} className={className}>
        {receiptNode}
      </div>
    );
  }

  const workerStatusWord =
    item.kind === "worker"
      ? item.interaction.kind === "permission"
        ? "待批准"
        : item.interaction.kind === "plan"
          ? "计划待批"
          : "待回答"
      : "";

  const stepper =
    displayItems.length > 1 ? (
      <span data-card-pager="" className="flex shrink-0 items-center gap-0.5 text-xs text-secondary tabular-nums">
        <IconButton icon={BackIcon} size="sm" variant="ghost" label="上一件" disabled={at === 0} onClick={() => stepTo(at - 1)} />
        <span data-card-pager-count="">
          {at + 1} / {displayItems.length}
        </span>
        <IconButton icon={ForwardIcon} size="sm" variant="ghost" label="下一件" disabled={at === displayItems.length - 1} onClick={() => stepTo(at + 1)} />
      </span>
    ) : undefined;

  // When this Worker is already open in the right panel, Leader collapses its card to one pointer line (layout 13.5).
  if (item.kind === "error" && item.card.collapsedToPointer) {
    return (
      <div ref={dockRef} className={className}>
        {receiptNode}
        <div className="flex items-center gap-1">
          <button
            type="button"
            data-pinned-ask={item.key}
            data-worker-error-pointer={item.card.sourceSessionId}
            onClick={() => (onFocusWorker ? onFocusWorker() : onOpenWorker(item.card.sourceSessionId))}
            className="flex min-h-ctl-md min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-lg border-hairline border-border bg-surface px-3 py-1.5 text-left text-sm text-secondary outline-none transition-colors duration-fast hover:bg-hover focus-visible:ring-2 focus-visible:ring-focus/45"
          >
            <StatusMark state="error" slot={false} />
            <span className="min-w-0 flex-1 truncate">
              <span className="font-medium text-text">{item.card.workerTitle}</span>
              {" · 出错"}
            </span>
            <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
          </button>
          {stepper}
        </div>
      </div>
    );
  }

  if (item.kind === "worker" && openWorkerId && openWorkerId === item.worker.id) {
    return (
      <div ref={dockRef} className={className}>
        {receiptNode}
        <div className="flex items-center gap-1">
          <button
            type="button"
            data-pinned-ask={item.key}
            data-worker-ask-pointer={item.worker.id}
            onClick={() => (onFocusWorker ? onFocusWorker() : onOpenWorker(item.worker.id))}
            className="flex min-h-ctl-md min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-lg border-hairline border-border bg-surface px-3 py-1.5 text-left text-sm text-secondary outline-none transition-colors duration-fast hover:bg-hover focus-visible:ring-2 focus-visible:ring-focus/45"
          >
            <StatusMark state="needs" slot={false} />
            <span className="min-w-0 flex-1 truncate">
              <span className="font-medium text-text">{nameOf(item.worker)}</span>
              {` · ${workerStatusWord}`}
            </span>
            <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
          </button>
          {stepper}
        </div>
      </div>
    );
  }

  const title =
    item.kind === "error"
      ? item.card.title
      : item.kind === "worker"
        ? item.interaction.kind === "permission"
          ? `「${nameOf(item.worker)}」${item.interaction.tool === "shell" ? "申请运行命令" : permissionToolWords(item.interaction.tool).title}`
          : `「${nameOf(item.worker)}」${workerStatusWord}`
        : `${nameOf(session)} ${item.kind === "own" && item.interaction.kind === "permission" ? "待批准" : item.kind === "own" && item.interaction.kind === "plan" ? "计划待批" : "待回答"}`;

  const usesOwnCard = item.kind === "message";

  const openChatBtn =
    item.kind === "worker" ? (
      <Button size="sm" variant="outline" onClick={() => onOpenWorker(item.worker.id)}>
        看对话
      </Button>
    ) : undefined;

  const header =
    item.kind === "worker"
      ? {
          title,
          action: item.interaction.kind !== "permission" ? openChatBtn : undefined,
          leftAction: item.interaction.kind === "permission" ? openChatBtn : undefined,
          trailing: stepper,
        }
      : stepper
        ? { trailing: stepper }
        : undefined;

  const slideClass =
    nav.pageDir === "next" ? "motion-pager-next" : nav.pageDir === "prev" ? "motion-pager-prev" : undefined;

  const currentItemId = itemInteractionId(item);
  const waitingComputerConfirm = Boolean(currentItemId && slowConfirmIds.has(currentItemId));

  const dockLabel = item.kind === "error" ? `${nameOf(session)}，运行出错` : `${nameOf(session)}，待处理`;

  return (
    <div ref={dockRef} className={className}>
      {receiptNode}
      <section data-pinned-ask={item.key} aria-label={dockLabel} className="-m-1">
        <InteractionDraftProvider store={draftStore}>
          <ScrollArea aria-label={dockLabel} edgeFade fadeFrom="bg" viewportClassName="max-h-dock">
            <div key={item.key} className={slideClass ? `${slideClass} flex flex-col gap-1.5 p-1` : "flex flex-col gap-1.5 p-1"}>
              {waitingComputerConfirm ? (
                <Notice tone="warning" live={false}>
                  还在等电脑确认
                </Notice>
              ) : null}
              {item.kind === "error" ? (
                <ApprovalCard
                  key={item.key}
                  variant="error"
                  bare
                  holdMs={0}
                  title={item.card.title}
                  command={item.card.command}
                  outputPreview={item.card.outputPreview ?? undefined}
                  inspectLabel={item.card.inspectLabel}
                  retryLabel={item.card.retryLabel ?? undefined}
                  headerTrailing={stepper}
                  onInspect={() => handleInspectError(item.card)}
                  onRetry={
                    item.card.retryTargetSessionId && item.card.retryLabel
                      ? () => handleRetryError(item.card, item.key)
                      : undefined
                  }
                />
              ) : usesOwnCard ? (
                <div className="motion-card-needs">
                  <Card padding="sm">
                    <div className="flex flex-col gap-3">
                      <div className="flex items-center gap-2">
                        <StatusMark state="needs" />
                        <span className="sr-only">{names.waiting}</span>
                        <h3 tabIndex={-1} data-card-heading="" className="min-w-0 flex-1 truncate text-base font-medium text-text outline-none">{title}</h3>
                        {stepper}
                      </div>
                      <MessageAsk key={item.key} session={session} onOpenWorker={onOpenWorker} />
                    </div>
                  </Card>
                </div>
              ) : item.kind === "own" ? (
                <InteractionCard
                  key={item.key}
                  interaction={item.interaction}
                  header={header}
                  onOpenTerminal={openTerminal}
                  onRespond={(r) => handleRespond(session.id, item.interaction, r, item.key)}
                />
              ) : (
                <InteractionCard
                  key={item.key}
                  interaction={item.interaction}
                  header={header}
                  onOpenTerminal={openTerminal}
                  onRespond={(r) => handleRespond(item.worker.id, item.interaction, r, item.key)}
                />
              )}
            </div>
          </ScrollArea>
        </InteractionDraftProvider>
      </section>
    </div>
  );
}

/** A question with no card: the words, and its quick answers as light buttons (1.6), sent as a message; else the input below answers. */
function MessageAsk({ session, onOpenWorker }: { session: Session; onOpenWorker: (workerId: string) => void }) {
  const transport = useTransport();
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [sent, setSent] = useState<string | null>(null);
  const text = session.escalation?.text ?? session.brief?.ask ?? "";
  const options = session.escalation?.options ?? [];
  const escalatedWorkerId =
    session.escalation?.card && session.escalation.card.sessionId !== session.id
      ? session.escalation.card.sessionId
      : undefined;
  return (
    <div className="flex flex-col gap-2">
      <p className="text-sm whitespace-pre-wrap text-text select-text">{text}</p>
      {sent ? (
        <ApprovalReceipt text={`已回答：${sent}`} fresh />
      ) : options.length ? (
        <div className="flex flex-wrap justify-end gap-2">
          {options.map((label, i) => (
            <Button
              key={label}
              size="sm"
              variant="outline"
              data-answer={i === 0 ? "" : undefined}
              busy={busy === label}
              disabled={busy !== null && busy !== label}
              onClick={() => {
                setBusy(label);
                setError(null);
                transport
                  .send(session.id, label)
                  .then(() => setSent(label))
                  .catch((e: unknown) => setError(failureText("没回答成", e)))
                  .finally(() => setBusy(null));
              }}
            >
              {label}
            </Button>
          ))}
        </div>
      ) : escalatedWorkerId ? (
        <div className="flex justify-end">
          <Button size="sm" variant="outline" onClick={() => onOpenWorker(escalatedWorkerId)}>
            看对话
          </Button>
        </div>
      ) : (
        <p className="text-xs text-secondary">在下面的输入框里回答</p>
      )}
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}
