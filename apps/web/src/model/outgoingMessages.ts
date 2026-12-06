import { useEffect, useMemo, useSyncExternalStore } from "react";

import {
  MaybeDoneError,
  SendUnconfirmedError,
  type Transport,
  type UploadedFile,
} from "./transport";
import type { AttachmentView, Delivery, DraftView, SessionDetail, TurnView } from "./types";

/** Live per-session cap on unconfirmed/in-flight local bubbles (`docs/ui-research.md` R3). */
export const MAX_OUTGOING_MESSAGES = 20;

/** Delay before showing `发送中` under an in-flight outgoing bubble. */
export const SHOW_SENDING_DELAY_MS = 600;

/** Idle window after `delivered` resolution before dropping unmatched commands/silent prompts. */
export const DELIVERED_EXPIRE_IDLE_MS = 20_000;

export type OutgoingStatus = "sending" | "delivered" | "unsure" | "maybe";

export interface OutgoingAnchor {
  detail?: SessionDetail;
  draft?: DraftView;
  working?: boolean;
}

export interface StartSendParams {
  clientMsgId: string;
  text: string;
  attachments?: readonly AttachmentView[];
  uploadedAttachments?: readonly UploadedFile[];
  delivery?: Delivery;
  anchor?: OutgoingAnchor;
}

export interface ReconcileInput {
  detail?: SessionDetail;
  draft?: DraftView;
  composerDraft?: string;
  working?: boolean;
}

export interface OutgoingMessage {
  readonly localId: string;
  readonly clientMsgIds: readonly string[];
  readonly originalClientMsgId: string;
  readonly text: string;
  readonly attachments?: readonly AttachmentView[];
  readonly uploadedAttachments?: readonly UploadedFile[];
  readonly delivery?: Delivery;
  readonly status: OutgoingStatus;
  readonly showSendingLabel: boolean;
  readonly retrying: boolean;
}

export interface OutgoingEntry extends OutgoingMessage {
  readonly anchorTurnId?: string;
  readonly anchorSeqTo: number;
  readonly baselineUserKeys: ReadonlySet<string>;
  readonly baselineQueuedCounts: ReadonlyMap<string, number>;
  readonly baselineDraftKey: string;
  readonly deliveredIdleSince?: number;
}

export type FailSendOutcome = "handled" | "restore" | "ignored";

interface TranscriptUserItem {
  key: string;
  turnIndex: number;
  seqTo: number;
  clientMsgId?: string;
  normText: string;
  attachments?: readonly AttachmentView[];
}

const EMPTY_LIST: readonly OutgoingEntry[] = [];

/** Normalizes message whitespace the same way the daemon compares prompts (`strings.Fields`). */
export function normalizeOutgoingText(text: string): string {
  return text.trim().replace(/\s+/gu, " ");
}

function draftKeyOf(draft?: DraftView): string {
  return draft ? `${draft.at}:${draft.text}` : "";
}

function attachmentsMatch(
  left?: readonly AttachmentView[],
  right?: readonly AttachmentView[],
): boolean {
  const a = left ?? [];
  const b = right ?? [];
  if (a.length === 0 || a.length !== b.length) return false;
  return a.every((item, index) => item.name === b[index]?.name);
}

function collectTranscriptItems(turns: readonly TurnView[]): TranscriptUserItem[] {
  const items: TranscriptUserItem[] = [];
  for (let turnIndex = 0; turnIndex < turns.length; turnIndex++) {
    const turn = turns[turnIndex];
    if (!turn) continue;
    const seqTo = turn.seqTo ?? 0;
    if (turn.cause === "you") {
      items.push({
        key: `turn:${turn.id}`,
        turnIndex,
        seqTo,
        clientMsgId: turn.clientMsgId,
        normText: normalizeOutgoingText(turn.prompt),
        attachments: turn.attachments,
      });
    }
    for (const block of turn.blocks) {
      if (block.kind !== "interjection") continue;
      items.push({
        key: `interj:${turn.id}:${block.id}`,
        turnIndex,
        seqTo,
        clientMsgId: block.clientMsgId,
        normText: normalizeOutgoingText(block.text),
        attachments: block.attachments,
      });
    }
  }
  return items;
}

function countQueuedTexts(detail?: SessionDetail): Map<string, number> {
  const counts = new Map<string, number>();
  for (const item of detail?.queued ?? []) {
    const norm = normalizeOutgoingText(item.text);
    counts.set(norm, (counts.get(norm) ?? 0) + 1);
  }
  return counts;
}

function fallbackStartIndex(
  entry: OutgoingEntry,
  turns: readonly TurnView[],
): number {
  if (!entry.anchorTurnId) return 0;
  const idx = turns.findIndex((turn) => turn.id === entry.anchorTurnId);
  if (idx >= 0) return idx;
  return entry.anchorSeqTo > 0 ? -1 : 0;
}

function entryMatchesItem(entry: OutgoingEntry, item: TranscriptUserItem): boolean {
  const norm = normalizeOutgoingText(entry.text);
  if (norm !== "") return item.normText === norm;
  return item.normText === "" && attachmentsMatch(entry.attachments, item.attachments);
}

/**
 * Computes which local entries have already been absorbed into the transcript,
 * daemon queue, or restored draft so they never render side-by-side.
 */
export function findMatchedOutgoingIds(
  entries: readonly OutgoingEntry[],
  input?: ReconcileInput,
): Set<string> {
  const matched = new Set<string>();
  if (entries.length === 0 || !input) return matched;

  const turns = input.detail?.turns ?? [];
  const items = collectTranscriptItems(turns);
  const claimedKeys = new Set<string>();

  // Pass 1: exact client_msg_id match anywhere in turns.
  for (const entry of entries) {
    if (entry.clientMsgIds.length === 0) continue;
    const hit = items.find(
      (item) =>
        !claimedKeys.has(item.key) &&
        Boolean(item.clientMsgId) &&
        entry.clientMsgIds.includes(item.clientMsgId as string),
    );
    if (hit) {
      claimedKeys.add(hit.key);
      matched.add(entry.localId);
    }
  }

  // Pass 2: fallback whitespace-normalized text (or attachment) match after the send anchor.
  for (const entry of entries) {
    if (matched.has(entry.localId)) continue;
    const startIdx = fallbackStartIndex(entry, turns);
    const hit = items.find((item) => {
      if (claimedKeys.has(item.key)) return false;
      if (entry.baselineUserKeys.has(item.key)) return false;
      if (startIdx >= 0) {
        if (item.turnIndex < startIdx) return false;
      } else if (item.seqTo <= entry.anchorSeqTo) {
        return false;
      }
      return entryMatchesItem(entry, item);
    });
    if (hit) {
      claimedKeys.add(hit.key);
      matched.add(entry.localId);
    }
  }

  // Pass 3: newly queued items shown in QueuedList swap in for the local bubble.
  const queuedCounts = countQueuedTexts(input.detail);
  const consumedQueued = new Map<string, number>();
  for (const entry of entries) {
    if (matched.has(entry.localId)) continue;
    const norm = normalizeOutgoingText(entry.text);
    if (norm === "" && !(entry.attachments?.length)) continue;
    const current = queuedCounts.get(norm) ?? 0;
    const baseline = entry.baselineQueuedCounts.get(norm) ?? 0;
    const used = consumedQueued.get(norm) ?? 0;
    if (current - baseline - used > 0) {
      consumedQueued.set(norm, used + 1);
      matched.add(entry.localId);
    }
  }

  // Pass 4: interrupted prompt restored back into the composer removes its local bubble.
  const draft = input.draft;
  if (draft) {
    const draftKey = draftKeyOf(draft);
    const draftNorm = normalizeOutgoingText(draft.text);
    const composerNorm = input.composerDraft !== undefined ? normalizeOutgoingText(input.composerDraft) : undefined;
    if (draftNorm !== "" && (composerNorm === undefined || composerNorm === draftNorm)) {
      for (const entry of entries) {
        if (matched.has(entry.localId)) continue;
        if (draftKey === entry.baselineDraftKey) continue;
        if (normalizeOutgoingText(entry.text) === draftNorm) {
          matched.add(entry.localId);
        }
      }
    }
  }

  return matched;
}

export function filterUnmatchedOutgoing(
  entries: readonly OutgoingEntry[],
  input?: ReconcileInput,
): readonly OutgoingEntry[] {
  if (entries.length === 0) return EMPTY_LIST;
  const matched = findMatchedOutgoingIds(entries, input);
  if (matched.size === 0) return entries;
  const remaining = entries.filter((entry) => !matched.has(entry.localId));
  return remaining.length === 0 ? EMPTY_LIST : remaining;
}

/** In-memory outgoing message tracker for one session. */
export class SessionOutgoingStore {
  private entries: OutgoingEntry[] = [];
  private readonly timers = new Map<string, ReturnType<typeof setTimeout>>();
  private readonly listeners = new Set<() => void>();
  private working = false;

  constructor(private readonly now: () => number = () => Date.now()) {}

  getSnapshot = (): readonly OutgoingEntry[] => this.entries;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  get(localId: string): OutgoingEntry | undefined {
    return this.entries.find((entry) => entry.localId === localId);
  }

  /** Records a new outgoing send immediately at tap time and starts the 0.6 s delay timer. */
  startSend(params: StartSendParams): string {
    if (params.anchor?.working !== undefined) this.working = params.anchor.working;
    const localId = crypto.randomUUID();
    const turns = params.anchor?.detail?.turns ?? [];
    const lastTurn = turns.at(-1);
    const baselineUserKeys = new Set(collectTranscriptItems(turns).map((item) => item.key));
    const entry: OutgoingEntry = {
      localId,
      clientMsgIds: [params.clientMsgId],
      originalClientMsgId: params.clientMsgId,
      text: params.text,
      ...(params.attachments?.length ? { attachments: params.attachments } : {}),
      ...(params.uploadedAttachments?.length ? { uploadedAttachments: params.uploadedAttachments } : {}),
      ...(params.delivery ? { delivery: params.delivery } : {}),
      status: "sending",
      showSendingLabel: false,
      retrying: false,
      ...(lastTurn ? { anchorTurnId: lastTurn.id } : {}),
      anchorSeqTo: lastTurn?.seqTo ?? 0,
      baselineUserKeys,
      baselineQueuedCounts: countQueuedTexts(params.anchor?.detail),
      baselineDraftKey: draftKeyOf(params.anchor?.draft),
    };
    const next = [...this.entries, entry];
    while (next.length > MAX_OUTGOING_MESSAGES) {
      const dropped = next.shift();
      if (dropped) this.clearTimer(dropped.localId);
    }
    this.entries = next;
    this.scheduleSendingLabel(localId);
    this.notify();
    return localId;
  }

  /** Transitions an in-flight bubble to `delivered` (waiting silently for transcript swap). */
  resolveSend(localId: string, working?: boolean): void {
    if (working !== undefined) this.working = working;
    this.clearTimer(localId);
    const idleSince = this.working ? undefined : this.now();
    this.updateEntry(localId, (entry) => ({
      ...entry,
      status: "delivered",
      showSendingLabel: false,
      retrying: false,
      ...(idleSince !== undefined ? { deliveredIdleSince: idleSince } : { deliveredIdleSince: undefined }),
    }));
    if (idleSince !== undefined && this.get(localId)) {
      this.scheduleDeliveredExpiry(localId, DELIVERED_EXPIRE_IDLE_MS);
    }
  }

  /**
   * Handles a failed send/retry attempt. Ambiguous errors keep the bubble as
   * `unsure` or `maybe`; definitive refusals (`NONE`) remove the bubble so the
   * caller restores text to the composer.
   */
  failSend(localId: string, error: unknown): FailSendOutcome {
    this.clearTimer(localId);
    if (!this.get(localId)) return "ignored";
    if (error instanceof SendUnconfirmedError) {
      this.updateEntry(localId, (entry) => ({
        ...entry,
        status: "unsure",
        showSendingLabel: false,
        retrying: false,
        deliveredIdleSince: undefined,
      }));
      return "handled";
    }
    if (error instanceof MaybeDoneError) {
      this.updateEntry(localId, (entry) => ({
        ...entry,
        status: "maybe",
        showSendingLabel: false,
        retrying: false,
        deliveredIdleSince: undefined,
      }));
      return "handled";
    }
    this.remove(localId);
    return "restore";
  }

  /** Switches an `unsure` bubble back to sending with a new client_msg_id and retry_of. */
  startRetry(localId: string, newClientMsgId: string): OutgoingEntry | undefined {
    const current = this.get(localId);
    if (!current || current.retrying) return undefined;
    this.clearTimer(localId);
    let updated: OutgoingEntry | undefined;
    this.updateEntry(localId, (entry) => {
      updated = {
        ...entry,
        clientMsgIds: [...entry.clientMsgIds, newClientMsgId],
        status: "sending",
        showSendingLabel: true,
        retrying: true,
        deliveredIdleSince: undefined,
      };
      return updated;
    });
    return updated;
  }

  /** Removes all stored entries (no-op unless needed by fixtures/tests). */
  seed(
    items: ReadonlyArray<{
      localId?: string;
      clientMsgId?: string;
      text: string;
      attachments?: readonly AttachmentView[];
      uploadedAttachments?: readonly UploadedFile[];
      delivery?: Delivery;
      status: OutgoingStatus;
      showSendingLabel?: boolean;
      retrying?: boolean;
    }>,
  ): void {
    for (const timer of this.timers.values()) clearTimeout(timer);
    this.timers.clear();
    this.entries = items.map((item, idx) => {
      const msgId = item.clientMsgId ?? `seed-cm-${idx + 1}`;
      return {
        localId: item.localId ?? `seed-${idx + 1}`,
        clientMsgIds: [msgId],
        originalClientMsgId: msgId,
        text: item.text,
        ...(item.attachments?.length ? { attachments: item.attachments } : {}),
        ...(item.uploadedAttachments?.length ? { uploadedAttachments: item.uploadedAttachments } : {}),
        ...(item.delivery ? { delivery: item.delivery } : {}),
        status: item.status,
        showSendingLabel: item.showSendingLabel ?? (item.status === "sending" && Boolean(item.retrying)),
        retrying: Boolean(item.retrying),
        anchorSeqTo: 0,
        baselineUserKeys: new Set<string>(),
        baselineQueuedCounts: new Map<string, number>(),
        baselineDraftKey: "",
      };
    });
    this.notify();
  }

  /** Reconciles stored entries against the latest transcript, queue, working state, and restored draft. */
  reconcile(input?: ReconcileInput): void {
    if (input?.working !== undefined) this.working = input.working;
    if (this.entries.length === 0 || !input) return;
    const matched = findMatchedOutgoingIds(this.entries, input);
    const queuedCounts = countQueuedTexts(input.detail);
    const now = this.now();

    let changed = matched.size > 0;
    const next: OutgoingEntry[] = [];
    for (const entry of this.entries) {
      if (matched.has(entry.localId)) {
        this.clearTimer(entry.localId);
        continue;
      }
      const adjustedBaseline = shrinkBaselineQueue(entry.baselineQueuedCounts, queuedCounts);
      let updated = adjustedBaseline !== entry.baselineQueuedCounts
        ? { ...entry, baselineQueuedCounts: adjustedBaseline }
        : entry;
      if (updated !== entry) changed = true;

      if (updated.status === "delivered") {
        if (this.working) {
          this.clearTimer(updated.localId);
          if (updated.deliveredIdleSince !== undefined) {
            updated = { ...updated, deliveredIdleSince: undefined };
            changed = true;
          }
        } else {
          const idleSince = updated.deliveredIdleSince ?? now;
          const elapsed = now - idleSince;
          if (elapsed >= DELIVERED_EXPIRE_IDLE_MS) {
            this.clearTimer(updated.localId);
            changed = true;
            continue;
          }
          if (updated.deliveredIdleSince === undefined) {
            updated = { ...updated, deliveredIdleSince: idleSince };
            changed = true;
            this.scheduleDeliveredExpiry(updated.localId, DELIVERED_EXPIRE_IDLE_MS - elapsed);
          } else if (!this.timers.has(updated.localId)) {
            this.scheduleDeliveredExpiry(updated.localId, DELIVERED_EXPIRE_IDLE_MS - elapsed);
          }
        }
      }

      next.push(updated);
    }
    if (!changed) return;
    this.entries = next.length === 0 ? (EMPTY_LIST as OutgoingEntry[]) : next;
    this.notify();
  }

  remove(localId: string): void {
    this.clearTimer(localId);
    if (!this.entries.some((entry) => entry.localId === localId)) return;
    const next = this.entries.filter((entry) => entry.localId !== localId);
    this.entries = next.length === 0 ? (EMPTY_LIST as OutgoingEntry[]) : next;
    this.notify();
  }

  clear(): void {
    for (const timer of this.timers.values()) clearTimeout(timer);
    this.timers.clear();
    if (this.entries.length === 0) return;
    this.entries = EMPTY_LIST as OutgoingEntry[];
    this.notify();
  }

  private scheduleSendingLabel(localId: string): void {
    this.clearTimer(localId);
    const timer = setTimeout(() => {
      this.timers.delete(localId);
      const entry = this.get(localId);
      if (!entry || entry.status !== "sending" || entry.showSendingLabel) return;
      this.updateEntry(localId, (current) => ({ ...current, showSendingLabel: true }));
    }, SHOW_SENDING_DELAY_MS);
    this.timers.set(localId, timer);
  }

  private scheduleDeliveredExpiry(localId: string, delayMs: number): void {
    this.clearTimer(localId);
    const timer = setTimeout(() => {
      this.timers.delete(localId);
      const entry = this.get(localId);
      if (!entry || entry.status !== "delivered" || this.working || entry.deliveredIdleSince === undefined) return;
      this.remove(localId);
    }, Math.max(0, delayMs));
    this.timers.set(localId, timer);
  }

  private clearTimer(localId: string): void {
    const timer = this.timers.get(localId);
    if (timer === undefined) return;
    clearTimeout(timer);
    this.timers.delete(localId);
  }

  private updateEntry(localId: string, updater: (entry: OutgoingEntry) => OutgoingEntry): void {
    let updated = false;
    const next = this.entries.map((entry) => {
      if (entry.localId !== localId) return entry;
      updated = true;
      return updater(entry);
    });
    if (!updated) return;
    this.entries = next;
    this.notify();
  }

  private notify(): void {
    for (const listener of this.listeners) listener();
  }
}

function shrinkBaselineQueue(
  baseline: ReadonlyMap<string, number>,
  current: ReadonlyMap<string, number>,
): ReadonlyMap<string, number> {
  let shrunk = false;
  for (const [text, count] of baseline) {
    if ((current.get(text) ?? 0) < count) {
      shrunk = true;
      break;
    }
  }
  if (!shrunk) return baseline;
  const next = new Map<string, number>();
  for (const [text, count] of baseline) {
    const bounded = Math.min(count, current.get(text) ?? 0);
    if (bounded > 0) next.set(text, bounded);
  }
  return next;
}

const stores = new WeakMap<Transport, Map<string, SessionOutgoingStore>>();

export function outgoingMessagesFor(transport: Transport, sessionId: string): SessionOutgoingStore {
  let bySession = stores.get(transport);
  if (!bySession) {
    bySession = new Map();
    stores.set(transport, bySession);
  }
  let store = bySession.get(sessionId);
  if (!store) {
    store = new SessionOutgoingStore();
    bySession.set(sessionId, store);
  }
  return store;
}

export function clearOutgoingMessages(transport: Transport): void {
  for (const store of stores.get(transport)?.values() ?? []) store.clear();
  stores.delete(transport);
}

/** Retries an `unsure` bubble under a fresh client_msg_id and `retryOf = originalClientMsgId`. */
export function retryOutgoingMessage(
  transport: Transport,
  sessionId: string,
  localId: string,
  options?: {
    anchor?: OutgoingAnchor;
    onRestore?: (text: string, error: unknown) => void;
  },
): Promise<void> | undefined {
  const store = outgoingMessagesFor(transport, sessionId);
  const nextId = crypto.randomUUID();
  const entry = store.startRetry(localId, nextId);
  if (!entry) return undefined;
  return transport
    .send(
      sessionId,
      entry.text,
      entry.delivery,
      nextId,
      entry.uploadedAttachments ? [...entry.uploadedAttachments] : undefined,
      { retryOf: entry.originalClientMsgId },
    )
    .then(
      () => {
        store.resolveSend(localId);
        if (options?.anchor) store.reconcile(options.anchor);
      },
      (error: unknown) => {
        const outcome = store.failSend(localId, error);
        if (outcome === "restore") options?.onRestore?.(entry.text, error);
      },
    );
}

/** Subscribes to live outgoing bubbles and returns only entries not yet in transcript/queue/draft. */
export function useOutgoingMessages(
  transport: Transport,
  sessionId: string,
  input?: ReconcileInput,
): { store: SessionOutgoingStore; entries: readonly OutgoingMessage[] } {
  const store = outgoingMessagesFor(transport, sessionId);
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
  const detail = input?.detail;
  const draft = input?.draft;
  const composerDraft = input?.composerDraft;
  const working = input?.working;

  const entries = useMemo(
    () => filterUnmatchedOutgoing(snapshot, { detail, draft, composerDraft }),
    [snapshot, detail, draft, composerDraft],
  );

  useEffect(() => {
    store.reconcile({ detail, draft, composerDraft, working });
  }, [store, detail, draft, composerDraft, working]);

  return { store, entries };
}
