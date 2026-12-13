// Client-side Finish workflow with 5 s undo window (docs/layout.md 13.8 & 14.5,
// docs/multiplatform.md 5.1, docs/protocol.md 5.12).
//
// Holds the Finish RPC on the client for 5 s (both for direct finish and after
// a user confirms interrupting running members). Undo cancels before anything
// is sent. Backgrounding or unloading the page inside the window flushes immediately.

import { useCallback, useEffect, useRef, useState } from "react";

import { sessionById } from "@/model/selectors";
import {
  isSessionBusy,
  isSessionFinished,
  pendingInteractionsOf,
  taskCapabilities,
  taskSessionTitle,
  type TaskEntry,
} from "@/model/tasks";
import { failureText, type Transport } from "@/model/transport";
import { hasUserTrouble } from "@/model/trouble";
import type { HubSnapshot, SessionView } from "@/model/types";
import { useAnnounce } from "@/ui/LiveRegion";
import { useToast } from "@/ui/Toast";

export const FINISH_UNDO_MS = 5000;
const POST_FINISH_HOLD_MS = 1500;

export type FinishTarget =
  | { kind: "task"; taskId: string; title: string; fallbackSessionId?: string }
  | { kind: "session"; sessionId: string; title: string };

export interface UnfinishedMember {
  sessionId: string;
  title: string;
  state: "error" | "needs" | "working";
  statusWord: string;
}

export interface FinishConfirmState {
  target: FinishTarget;
  members: UnfinishedMember[];
}

export interface ActiveFinishUndo {
  id: string;
  title: string;
  undo: () => void;
}

function makeFinishRequestId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `fin-${crypto.randomUUID()}`;
  }
  return `fin-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

function memberUnfinishedInfo(hub: HubSnapshot, session: SessionView): UnfinishedMember | null {
  if (session.paneUnverified || isSessionFinished(session) || session.ended) return null;
  const cards = pendingInteractionsOf(hub, session.id);
  if (cards.length > 0) {
    const first = cards[0]!;
    const statusWord = first.kind === "permission" ? "待批准" : first.kind === "plan" ? "计划待批" : "待回答";
    return { sessionId: session.id, title: taskSessionTitle(session), state: "needs", statusWord };
  }
  if (hasUserTrouble(hub, session)) {
    return { sessionId: session.id, title: taskSessionTitle(session), state: "needs", statusWord: "待回答" };
  }
  if (session.attention === "waiting" || (session.pendingCards ?? 0) > 0) {
    return {
      sessionId: session.id,
      title: taskSessionTitle(session),
      state: "needs",
      statusWord: session.role === "worker" ? "待批准" : "待回答",
    };
  }
  if (
    isSessionBusy(session) ||
    (hub.details[session.id]?.queued?.length ?? 0) > 0 ||
    Boolean(session.draft?.text.trim()) ||
    Boolean(session.headlessMove && session.headlessMove.phase !== "succeeded" && session.headlessMove.phase !== "failed")
  ) {
    return { sessionId: session.id, title: taskSessionTitle(session), state: "working", statusWord: "工作中" };
  }
  return null;
}

/**
 * Pure local preflight check: lists members of a task or session that would be
 * interrupted if finished right now (docs/protocol.md 5.12, docs/layout.md 13.8).
 */
export function unfinishedMembersOf(
  hub: HubSnapshot,
  target: FinishTarget,
  task?: TaskEntry,
): UnfinishedMember[] {
  const candidates: SessionView[] = [];
  const seen = new Set<string>();
  const add = (s: SessionView | undefined) => {
    if (!s || seen.has(s.id)) return;
    seen.add(s.id);
    candidates.push(s);
  };

  if (target.kind === "task") {
    if (task) {
      for (const lid of task.allLeaderIds) add(sessionById(hub, lid));
      for (const w of task.workers) add(sessionById(hub, w.id));
    } else {
      for (const s of hub.sessions) {
        if (s.taskId === target.taskId) add(s);
      }
      if (target.fallbackSessionId) {
        const leader = sessionById(hub, target.fallbackSessionId);
        add(leader);
        for (const s of hub.sessions) {
          if (s.role === "worker" && s.parentId === target.fallbackSessionId) add(s);
        }
      }
    }
  } else {
    const root = sessionById(hub, target.sessionId);
    add(root);
    for (const s of hub.sessions) {
      if (s.role === "worker" && s.parentId === target.sessionId) add(s);
    }
  }

  const out: UnfinishedMember[] = [];
  for (const s of candidates) {
    const info = memberUnfinishedInfo(hub, s);
    if (info) out.push(info);
  }
  return out;
}

interface PendingFinishEntry {
  id: string;
  target: FinishTarget;
  confirm: boolean;
  requestId: string;
  timer: ReturnType<typeof setTimeout>;
  restore?: () => void;
}

export function usePhoneFinish(
  hub: HubSnapshot,
  transport: Transport,
  options?: {
    /** Look up TaskEntry by taskId for local preflight inspection. */
    findTask?: (taskId: string) => TaskEntry | undefined;
    /** Called immediately when a finish enters the 5 s undo window; may return a restore callback for Undo. */
    onOptimisticHide?: (target: FinishTarget) => (() => void) | void;
    /** Preview helper: start with a confirmation state already open on mount. */
    initialConfirm?: FinishConfirmState | (() => FinishConfirmState | null) | null;
    undoMs?: number;
  },
) {
  const toast = useToast();
  const announce = useAnnounce();
  const undoMs = options?.undoMs ?? FINISH_UNDO_MS;
  const canFinish = taskCapabilities(hub).canFinish && typeof transport.finish === "function";

  const [finishingTaskIds, setFinishingTaskIds] = useState<ReadonlySet<string>>(() => new Set());
  const [finishingSessionIds, setFinishingSessionIds] = useState<ReadonlySet<string>>(() => new Set());
  const [confirmState, setConfirmState] = useState<FinishConfirmState | null>(() => {
    const init = options?.initialConfirm;
    return typeof init === "function" ? init() : (init ?? null);
  });
  const [activeUndo, setActiveUndo] = useState<ActiveFinishUndo | null>(null);

  const pendingRef = useRef<Map<string, PendingFinishEntry>>(new Map());
  const holdTimersRef = useRef<Set<ReturnType<typeof setTimeout>>>(new Set());
  const hubRef = useRef(hub);
  const transportRef = useRef(transport);
  const optionsRef = useRef(options);
  useEffect(() => {
    hubRef.current = hub;
    transportRef.current = transport;
    optionsRef.current = options;
  });

  const markOptimistic = useCallback((target: FinishTarget, hidden: boolean) => {
    if (target.kind === "task") {
      setFinishingTaskIds((prev) => {
        if (hidden ? prev.has(target.taskId) : !prev.has(target.taskId)) return prev;
        const next = new Set(prev);
        if (hidden) next.add(target.taskId);
        else next.delete(target.taskId);
        return next;
      });
    } else {
      setFinishingSessionIds((prev) => {
        if (hidden ? prev.has(target.sessionId) : !prev.has(target.sessionId)) return prev;
        const next = new Set(prev);
        if (hidden) next.add(target.sessionId);
        else next.delete(target.sessionId);
        return next;
      });
    }
  }, []);

  const flushEntry = useCallback(
    (entryId: string) => {
      const entry = pendingRef.current.get(entryId);
      if (!entry) return;
      clearTimeout(entry.timer);
      pendingRef.current.delete(entryId);
      setActiveUndo((cur) => (cur?.id === entryId ? null : cur));

      const finishFn = transportRef.current.finish;
      if (!finishFn) {
        markOptimistic(entry.target, false);
        return;
      }

      const isSyntheticTask = entry.target.kind === "task" && entry.target.taskId.startsWith("session:");
      const input =
        entry.target.kind === "task" && !isSyntheticTask
          ? { taskId: entry.target.taskId, confirm: entry.confirm, requestId: entry.requestId }
          : {
              sessionId:
                entry.target.kind === "session"
                  ? entry.target.sessionId
                  : (entry.target.fallbackSessionId ?? entry.target.taskId.slice("session:".length)),
              confirm: entry.confirm,
              requestId: entry.requestId,
            };

      void finishFn(input).then(
        (running) => {
          if (running.length > 0) {
            // Race: a member became busy during the 5 s window; roll back and ask to confirm.
            markOptimistic(entry.target, false);
            entry.restore?.();
            const currentHub = hubRef.current;
            const members: UnfinishedMember[] = running.map((sid) => {
              const s = sessionById(currentHub, sid);
              const detected = s ? memberUnfinishedInfo(currentHub, s) : null;
              return (
                detected ?? {
                  sessionId: sid,
                  title: s ? taskSessionTitle(s) : sid,
                  state: "working",
                  statusWord: "工作中",
                }
              );
            });
            setConfirmState({ target: entry.target, members });
            return;
          }
          // Hold optimistic state briefly so the UI does not flicker before the fleet update lands.
          const hold = setTimeout(() => {
            holdTimersRef.current.delete(hold);
            markOptimistic(entry.target, false);
          }, POST_FINISH_HOLD_MS);
          holdTimersRef.current.add(hold);
        },
        (err: unknown) => {
          markOptimistic(entry.target, false);
          entry.restore?.();
          toast.error(failureText("没完成成", err));
        },
      );
    },
    [markOptimistic, toast],
  );

  const flushAll = useCallback(() => {
    const ids = [...pendingRef.current.keys()];
    for (const id of ids) flushEntry(id);
  }, [flushEntry]);

  const undoEntry = useCallback(
    (entryId: string) => {
      const entry = pendingRef.current.get(entryId);
      if (!entry) return;
      clearTimeout(entry.timer);
      pendingRef.current.delete(entryId);
      setActiveUndo((cur) => (cur?.id === entryId ? null : cur));
      markOptimistic(entry.target, false);
      entry.restore?.();
      announce(`已撤销完成「${entry.target.title}」`);
    },
    [announce, markOptimistic],
  );

  const stageUndo = useCallback(
    (target: FinishTarget, confirm: boolean) => {
      const requestId = makeFinishRequestId();
      const id = requestId;
      markOptimistic(target, true);
      const restore = optionsRef.current?.onOptimisticHide?.(target) ?? undefined;
      const timer = setTimeout(() => flushEntry(id), undoMs);
      pendingRef.current.set(id, { id, target, confirm, requestId, timer, restore });
      setActiveUndo({
        id,
        title: target.title,
        undo: () => undoEntry(id),
      });
      announce(`已完成「${target.title}」`);
    },
    [announce, flushEntry, markOptimistic, undoEntry, undoMs],
  );

  const requestFinish = useCallback(
    (target: FinishTarget) => {
      const currentHub = hubRef.current;
      if (!taskCapabilities(currentHub).canFinish || typeof transportRef.current.finish !== "function") return;
      const task = target.kind === "task" ? optionsRef.current?.findTask?.(target.taskId) : undefined;
      const members = unfinishedMembersOf(currentHub, target, task);
      if (members.length > 0) {
        setConfirmState({ target, members });
        return;
      }
      stageUndo(target, false);
    },
    [stageUndo],
  );

  const confirmFinish = useCallback(() => {
    if (!confirmState) return;
    const { target } = confirmState;
    setConfirmState(null);
    stageUndo(target, true);
  }, [confirmState, stageUndo]);

  const cancelConfirm = useCallback(() => {
    setConfirmState(null);
  }, []);

  // Flush any pending finish immediately when app backgrounds or page unloads (task-phone-web.md).
  useEffect(() => {
    if (typeof document === "undefined" || typeof window === "undefined") return;
    const onVisibility = () => {
      if (document.visibilityState === "hidden") flushAll();
    };
    const onUnload = () => flushAll();
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pagehide", onUnload);
    window.addEventListener("beforeunload", onUnload);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener("pagehide", onUnload);
      window.removeEventListener("beforeunload", onUnload);
    };
  }, [flushAll]);

  // Flush pending finishes on unmount so navigating away never drops a scheduled finish.
  useEffect(() => {
    const holdTimers = holdTimersRef.current;
    return () => {
      flushAll();
      holdTimers.forEach(clearTimeout);
      holdTimers.clear();
    };
  }, [flushAll]);

  return {
    canFinish,
    finishingTaskIds,
    finishingSessionIds,
    confirmState,
    activeUndo,
    requestFinish,
    confirmFinish,
    cancelConfirm,
    flushAll,
  };
}
