import { useEffect, useLayoutEffect, useRef, useState } from "react";

import {
  canActOnHeadlessMove,
  hasHeadlessMoveOffer,
  headlessMoveConfirmCopy,
  headlessMoveFailureText,
  headlessMovePhaseLabel,
  headlessMoveStepInfo,
  isHeadlessMoveInProgress,
  isSessionAtWork,
  shouldShowHeadlessMoveOfferNotice,
} from "@/model/headlessMove";
import { useHub, useTransport } from "@/model/hub";
import type { HeadlessMovePhase, SessionDetail, SessionView as Session } from "@/model/types";
import { Button } from "@/ui/Button";
import { AlertIcon, ForwardIcon, InfoIcon, MoveToHeadlessIcon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";
import { usePaneVisible } from "@/ui/paneVisible";
import { Sheet } from "@/ui/Sheet";
import { Spinner } from "@/ui/Spinner";

export type HeadlessMovePendingAction = "start" | "interrupt" | "cancel" | null;

export interface HeadlessMoveController {
  confirmOpen: boolean;
  setConfirmOpen: (open: boolean) => void;
  openConfirm: () => void;
  pendingAction: HeadlessMovePendingAction;
  requestError: string | null;
  clearError: () => void;
  submitMove: (interrupt: boolean) => Promise<void>;
  interruptWaiting: () => Promise<void>;
  cancelWaiting: () => Promise<void>;
}

/**
 * Replaces the current session route when the open session transitions into
 * `phase === "succeeded"` while visible on screen (docs/protocol.md §5.11).
 * Opening an already-succeeded session does not jump.
 */
export function useHeadlessMoveJump(
  session: Session | undefined,
  onReplaceSession?: (id: string) => void,
): void {
  const visible = usePaneVisible();
  const prevRef = useRef<{ id: string; phase: HeadlessMovePhase | undefined } | null>(null);
  const replaceRef = useRef(onReplaceSession);
  useLayoutEffect(() => {
    replaceRef.current = onReplaceSession;
  });

  const sessionId = session?.id;
  const phase = session?.headlessMove?.phase;
  const replacement = session?.headlessMove?.replacement;

  useEffect(() => {
    if (!sessionId) {
      prevRef.current = null;
      return;
    }
    const prev = prevRef.current;
    if (!prev || prev.id !== sessionId) {
      prevRef.current = { id: sessionId, phase };
      return;
    }
    const transitionedToSucceeded = prev.phase !== "succeeded" && phase === "succeeded";
    prevRef.current = { id: sessionId, phase };
    if (transitionedToSucceeded && visible && replacement) {
      replaceRef.current?.(replacement);
    }
  }, [sessionId, phase, replacement, visible]);
}

/** Shared state for the confirm sheet, in-flight request lock, and notice-slot error. */
export function useHeadlessMoveController(
  session: Session | undefined,
  { defaultConfirmOpen = false }: { defaultConfirmOpen?: boolean } = {},
): HeadlessMoveController {
  const hub = useHub();
  const transport = useTransport();
  const canOffer = hasHeadlessMoveOffer(hub.hub, session);
  const [confirmState, setConfirmState] = useState<{ sessionId: string; open: boolean } | null>(() =>
    defaultConfirmOpen && session && canOffer ? { sessionId: session.id, open: true } : null,
  );
  const [errorState, setErrorState] = useState<{ sessionId: string; message: string } | null>(null);
  const [pendingState, setPendingState] = useState<{ sessionId: string; kind: Exclude<HeadlessMovePendingAction, null> } | null>(null);
  const inFlightRef = useRef(false);

  const sessionId = session?.id;
  const confirmOpen = Boolean(sessionId && canOffer && confirmState?.sessionId === sessionId && confirmState.open);
  const requestError = sessionId && errorState?.sessionId === sessionId ? errorState.message : null;
  const pendingAction: HeadlessMovePendingAction =
    sessionId && pendingState?.sessionId === sessionId ? pendingState.kind : null;

  const setConfirmOpen = (open: boolean) => {
    if (!sessionId) return;
    if (!open && inFlightRef.current) return;
    setConfirmState(open ? { sessionId, open: true } : null);
  };

  const openConfirm = () => {
    if (!sessionId || !canOffer || inFlightRef.current) return;
    setErrorState(null);
    setConfirmState({ sessionId, open: true });
  };

  const clearError = () => setErrorState(null);

  const runRequest = async (
    kind: Exclude<HeadlessMovePendingAction, null>,
    options: { interrupt?: boolean; cancel?: boolean },
    closeSheetOnSettle: boolean,
  ) => {
    if (!sessionId || inFlightRef.current) return;
    inFlightRef.current = true;
    setPendingState({ sessionId, kind });
    setErrorState(null);
    try {
      await transport.moveToHeadless(sessionId, options);
      if (closeSheetOnSettle) setConfirmState(null);
    } catch (error) {
      if (closeSheetOnSettle) setConfirmState(null);
      setErrorState({ sessionId, message: error instanceof Error ? error.message : String(error) });
    } finally {
      inFlightRef.current = false;
      setPendingState((cur) => (cur?.sessionId === sessionId ? null : cur));
    }
  };

  return {
    confirmOpen,
    setConfirmOpen,
    openConfirm,
    pendingAction,
    requestError,
    clearError,
    submitMove: (interrupt: boolean) => runRequest(interrupt ? "interrupt" : "start", interrupt ? { interrupt: true } : {}, true),
    interruptWaiting: () => runRequest("interrupt", { interrupt: true }, false),
    cancelWaiting: () => runRequest("cancel", { cancel: true }, false),
  };
}

/** Confirm sheet opened from the notice action or header 「切到无头」 menu item. */
export function HeadlessMoveConfirmSheet({
  open,
  onOpenChange,
  session,
  detail,
  pendingAction,
  onSubmit,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  session: Session;
  detail?: SessionDetail;
  pendingAction: HeadlessMovePendingAction;
  onSubmit: (interrupt: boolean) => Promise<void>;
}) {
  const hub = useHub();
  const busy = pendingAction !== null;
  const atWork = isSessionAtWork(session, detail);
  const copy = headlessMoveConfirmCopy(session.headlessMove?.offerMethod);
  const connected = hub.hub.connected;

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!busy) onOpenChange(next);
      }}
      title="切到无头"
    >
      <div className="flex flex-col gap-3">
        <p className="text-sm text-text">{copy.body}</p>
        <p className="rounded-lg border border-border bg-surface px-3 py-2 text-xs text-secondary">{copy.steps}</p>
        {copy.smallPrint ? <p className="text-xs text-secondary">{copy.smallPrint}</p> : null}
        <p className="text-sm text-secondary">{copy.assurance}</p>
        <div className="flex flex-wrap justify-end gap-2 pt-2">
          <Button variant="ghost" disabled={busy} onClick={() => onOpenChange(false)}>
            取消
          </Button>
          {atWork ? (
            <>
              <Button
                variant="secondary"
                busy={pendingAction === "interrupt"}
                disabled={busy || !connected}
                onClick={() => void onSubmit(true)}
              >
                中断后切换
              </Button>
              <Button
                variant="primary"
                busy={pendingAction === "start"}
                disabled={busy || !connected}
                onClick={() => void onSubmit(false)}
              >
                等这一轮结束再切
              </Button>
            </>
          ) : (
            <Button
              variant="primary"
              busy={pendingAction === "start"}
              disabled={busy || !connected}
              onClick={() => void onSubmit(false)}
            >
              <MoveToHeadlessIcon aria-hidden />
              切到无头
            </Button>
          )}
        </div>
      </div>
    </Sheet>
  );
}

/**
 * Slot right under the session header for 「切到无头」 offer, progress,
 * failure, unknown, and 「已切到无头 ›」 link (docs/protocol.md §5.11).
 * Also watches for live transition into `succeeded` to replace the route.
 */
export function HeadlessMoveNotice({
  session,
  controller: externalController,
  onOpenSession,
  onReplaceSession,
  defaultConfirmOpen = false,
}: {
  session: Session;
  controller?: HeadlessMoveController;
  onOpenSession?: (id: string) => void;
  onReplaceSession?: (id: string) => void;
  defaultConfirmOpen?: boolean;
}) {
  const hub = useHub();
  const detail = hub.details[session.id];
  const localController = useHeadlessMoveController(session, { defaultConfirmOpen });
  const ctrl = externalController ?? localController;

  useHeadlessMoveJump(session, onReplaceSession ?? onOpenSession);

  const hm = session.headlessMove;
  const phase = hm?.phase;
  const canAct = canActOnHeadlessMove(hub.hub);
  const connected = hub.hub.connected;
  const busy = ctrl.pendingAction !== null;

  const errorBlock = ctrl.requestError ? (
    <Notice tone="error" onDismiss={ctrl.clearError}>
      {ctrl.requestError}
    </Notice>
  ) : null;

  let banner: React.ReactNode = null;

  // 1. SUCCEEDED or replacement set: always show link even for non-owners / hubs without capability.
  if (phase === "succeeded" || hm?.replacement) {
    const replacement = hm?.replacement;
    banner = (
      <div data-headless-move="succeeded" className="shrink-0 border-b border-border bg-surface px-4 py-1 sm:px-6">
        <div className="mx-auto flex w-full max-w-chat flex-col gap-2">
          {replacement ? (
            <button
              type="button"
              onClick={() => onOpenSession?.(replacement)}
              className="flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-sm text-text outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
            >
              <span className="min-w-0 flex-1">已切到无头</span>
              <ForwardIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
            </button>
          ) : (
            <div className="flex min-h-ctl-md items-center px-2 py-1 text-sm text-secondary">已切到无头</div>
          )}
          {errorBlock}
        </div>
      </div>
    );
  } else if (hm && isHeadlessMoveInProgress(phase)) {
    // 2. Active progress phase (WAITING / HANDOFF / ENDING / STARTING): shown for any role.
    const label = headlessMovePhaseLabel(phase) ?? "";
    const step = headlessMoveStepInfo(hm);
    banner = (
      <output data-headless-move={phase} className="block shrink-0 border-b border-border bg-surface px-4 py-2 sm:px-6">
        <div className="mx-auto flex w-full max-w-chat flex-col gap-2">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
            <div className="flex min-w-0 flex-1 items-center gap-2">
              <Spinner size="sm" />
              <span className="min-w-0 text-sm text-text">{label}</span>
              {step ? (
                <span className="shrink-0 text-xs text-tertiary tabular-nums">
                  {step.current}/{step.total}
                </span>
              ) : null}
            </div>
            {phase === "waiting" && canAct ? (
              <div className="flex shrink-0 items-center gap-1.5">
                {!hm.interrupt ? (
                  <Button
                    size="sm"
                    variant="secondary"
                    busy={ctrl.pendingAction === "interrupt"}
                    disabled={busy || !connected}
                    onClick={() => void ctrl.interruptWaiting()}
                  >
                    中断后切换
                  </Button>
                ) : null}
                <Button
                  size="sm"
                  variant="ghost"
                  busy={ctrl.pendingAction === "cancel"}
                  disabled={busy || !connected}
                  onClick={() => void ctrl.cancelWaiting()}
                >
                  取消
                </Button>
              </div>
            ) : null}
          </div>
          {errorBlock}
        </div>
      </output>
    );
  } else if (phase === "unknown") {
    // 3. UNKNOWN: waiting for machine report.
    banner = (
      <output data-headless-move="unknown" className="block shrink-0 border-b border-border bg-surface px-4 py-2 sm:px-6">
        <div className="mx-auto flex w-full max-w-chat flex-col gap-2">
          <div className="flex items-start gap-2">
            <InfoIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-secondary" />
            <span className="min-w-0 flex-1 text-sm text-secondary">{headlessMovePhaseLabel("unknown")}</span>
          </div>
          {errorBlock}
        </div>
      </output>
    );
  } else if (hm && phase === "failed") {
    // 4. FAILED: reason + old_running clause + optional detail + 「再试」 when offer returns.
    const canRetry = canAct && Boolean(hm.targetEnvId);
    banner = (
      <div data-headless-move="failed" role="alert" className="shrink-0 border-b border-border bg-surface px-4 py-2 sm:px-6">
        <div className="mx-auto flex w-full max-w-chat flex-col gap-2">
          <div className="flex flex-wrap items-start gap-x-3 gap-y-1.5">
            <div className="flex min-w-0 flex-1 items-start gap-2">
              <AlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <p className="text-sm text-text">{headlessMoveFailureText(hm)}</p>
                {hm.detail ? <p className="break-words text-xs text-secondary">{hm.detail}</p> : null}
              </div>
            </div>
            {canRetry ? (
              <Button size="sm" variant="secondary" disabled={busy || !connected} onClick={ctrl.openConfirm}>
                再试
              </Button>
            ) : null}
          </div>
          {errorBlock}
        </div>
      </div>
    );
  } else if (shouldShowHeadlessMoveOfferNotice(hub.hub, session)) {
    // 5. Quiet offer notice (Keeper & Leader only; neutral tone, no dismiss).
    banner = (
      <div data-headless-move="offer" className="shrink-0 border-b border-border bg-surface px-4 py-2 sm:px-6">
        <div className="mx-auto flex w-full max-w-chat flex-col gap-2">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
            <span className="min-w-0 flex-1 text-sm text-secondary">这个会话在终端里跑，切到无头更稳</span>
            <Button size="sm" variant="ghost" disabled={busy || !connected} onClick={ctrl.openConfirm}>
              <MoveToHeadlessIcon aria-hidden />
              切到无头
            </Button>
          </div>
          {errorBlock}
        </div>
      </div>
    );
  } else if (errorBlock) {
    // 6. Request error (e.g. from header menu on a solo session).
    banner = (
      <div data-headless-move="error" className="shrink-0 border-b border-border bg-surface px-4 py-2 sm:px-6">
        <div className="mx-auto w-full max-w-chat">{errorBlock}</div>
      </div>
    );
  }

  return (
    <>
      {banner}
      <HeadlessMoveConfirmSheet
        open={ctrl.confirmOpen}
        onOpenChange={ctrl.setConfirmOpen}
        session={session}
        detail={detail}
        pendingAction={ctrl.pendingAction}
        onSubmit={ctrl.submitMove}
      />
    </>
  );
}

/** Quiet line at the top of a moved headless session's timeline: 「从终端切过来 ›」. */
export function MovedFromLine({
  session,
  onOpenSession,
}: {
  session: Session;
  onOpenSession?: (id: string) => void;
}) {
  const movedFrom = session.headlessMove?.movedFrom;
  if (!movedFrom) return null;
  return (
    <div data-moved-from={movedFrom} className="flex">
      <button
        type="button"
        onClick={() => onOpenSession?.(movedFrom)}
        className="inline-flex min-h-ctl-md cursor-pointer items-center gap-1 rounded-md px-1.5 text-xs text-secondary outline-none select-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45"
      >
        <span>从终端切过来</span>
        <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
      </button>
    </div>
  );
}
