import { useEffect, useRef, useState } from "react";

import { cn } from "./cn";
import { IconButton } from "./IconButton";
import { SendIcon, StopIcon } from "./icons";
import { Tooltip } from "./Tooltip";

/** How long the stop button stays busy after an accepted interrupt before it can be pressed again. */
export const STOP_RETRY_MS = 10_000;

/**
 * Shared interrupt lifecycle for both composers: guards against double-sends,
 * keeps the stop button busy after click/Esc until the turn leaves `working`
 * (or the session changes), and clears busy immediately if the call rejects.
 */
export function useComposerInterrupt({
  working = false,
  canInterrupt = false,
  empty,
  blocked = false,
  stopping: controlledStopping,
  onInterrupt,
  sessionKey,
}: {
  working?: boolean;
  canInterrupt?: boolean;
  empty: boolean;
  blocked?: boolean;
  stopping?: boolean;
  onInterrupt?: () => void | Promise<unknown>;
  sessionKey?: string;
}) {
  const [stoppingState, setStoppingState] = useState<{ session: string | undefined } | null>(null);
  const inFlightRef = useRef<{ session: string | undefined } | null>(null);

  if (stoppingState && (!working || stoppingState.session !== sessionKey)) {
    setStoppingState(null);
  }

  useEffect(() => {
    if (inFlightRef.current && (!working || inFlightRef.current.session !== sessionKey)) {
      inFlightRef.current = null;
    }
  }, [working, sessionKey]);

  const internalStopping = Boolean(stoppingState && working && stoppingState.session === sessionKey);
  const stopping = Boolean(controlledStopping || internalStopping);
  const active = Boolean(working && canInterrupt && onInterrupt !== undefined);
  const canEscInterrupt = Boolean(active && empty && !blocked && !stopping);

  const trigger = () => {
    if (!active || !onInterrupt || controlledStopping) return;
    if (inFlightRef.current && inFlightRef.current.session === sessionKey) return;
    const token = { session: sessionKey };
    const release = () => {
      if (inFlightRef.current === token) inFlightRef.current = null;
      setStoppingState((cur) => (cur === token ? null : cur));
    };
    inFlightRef.current = token;
    setStoppingState(token);
    try {
      const res = onInterrupt();
      if (res && typeof (res as PromiseLike<unknown>).then === "function") {
        Promise.resolve(res).then(
          () => {
            // The call went through but the turn may not end (the agent ignored it): let the user press stop again.
            setTimeout(release, STOP_RETRY_MS);
          },
          release,
        );
      } else {
        setTimeout(release, STOP_RETRY_MS);
      }
    } catch {
      release();
    }
  };

  return { stopping, canEscInterrupt, trigger };
}

export interface ComposerSendSlotProps {
  working?: boolean;
  canInterrupt?: boolean;
  empty: boolean;
  sendLabel: string;
  sendHint?: string;
  sendBlocked?: string;
  stopLabel?: string;
  stopping?: boolean;
  size?: "sm" | "md";
  sessionKey?: string;
  onSend: () => void;
  onInterrupt?: () => void | Promise<unknown>;
}

/**
 * Shared Send / Stop action slot for `Composer` and layout I's `SendBox`:
 * - Idle or no interrupt cap: primary round Send button.
 * - Running + empty: primary slot swaps Send -> filled neutral Stop (square icon, Esc hint).
 * - Running + text/attachments: primary slot shows Send, and a small round ghost Stop button
 *   appears just left of it (with 8 px gap-2 for coarse touch targets, ui-guidelines 2.6).
 */
export function ComposerSendSlot({
  working = false,
  canInterrupt = false,
  empty,
  sendLabel,
  sendHint,
  sendBlocked,
  stopLabel = "中断这一轮",
  stopping: controlledStopping,
  size = "md",
  sessionKey,
  onSend,
  onInterrupt,
}: ComposerSendSlotProps) {
  const managed = useComposerInterrupt({
    working,
    canInterrupt,
    empty,
    blocked: Boolean(sendBlocked),
    stopping: controlledStopping,
    onInterrupt,
    sessionKey,
  });
  const isStopping = controlledStopping !== undefined ? controlledStopping : managed.stopping;
  const handleInterrupt = () => {
    if (controlledStopping !== undefined) {
      if (!isStopping) void onInterrupt?.();
      return;
    }
    managed.trigger();
  };

  const interruptEnabled = Boolean(working && canInterrupt && onInterrupt !== undefined);
  const showPrimaryStop = Boolean(interruptEnabled && empty && !sendBlocked);
  const showSecondaryStop = Boolean(interruptEnabled && !empty);

  // Both glyphs stay mounted inside the primary button so Idle <-> Running-empty
  // cross-fades and scales using the motion tokens without layout shift.
  const primaryGlyph = (
    <span className="relative inline-flex size-4 items-center justify-center">
      <SendIcon
        aria-hidden
        className={cn(
          "absolute inset-0 m-auto transition-[opacity,scale] duration-fast ease-out motion-reduce:scale-100",
          showPrimaryStop ? "scale-75 opacity-0" : "scale-100 opacity-100",
        )}
      />
      <StopIcon
        aria-hidden
        className={cn(
          "absolute inset-0 m-auto transition-[opacity,scale] duration-fast ease-out motion-reduce:scale-100",
          showPrimaryStop ? "scale-100 opacity-100" : "scale-75 opacity-0",
        )}
      />
    </span>
  );

  const primaryButton = showPrimaryStop ? (
    <IconButton
      icon={StopIcon}
      glyph={primaryGlyph}
      label={stopLabel}
      hint="Esc"
      keyShortcuts="Escape"
      variant="primary"
      shape="round"
      size={size}
      busy={isStopping}
      onClick={handleInterrupt}
    />
  ) : sendBlocked ? (
    <Tooltip label={sendBlocked}>
      <span className="inline-flex">
        <IconButton icon={SendIcon} glyph={primaryGlyph} label={sendBlocked} variant="primary" shape="round" size={size} disabled noTooltip />
      </span>
    </Tooltip>
  ) : (
    <IconButton
      icon={SendIcon}
      glyph={primaryGlyph}
      label={sendLabel}
      hint={sendHint}
      variant="primary"
      shape="round"
      size={size}
      onClick={onSend}
    />
  );

  return (
    <div className="flex shrink-0 items-center gap-2">
      {showSecondaryStop ? (
        <span className="inline-flex motion-fade">
          <IconButton
            icon={StopIcon}
            label={stopLabel}
            variant="ghost"
            shape="round"
            size="sm"
            busy={isStopping}
            onClick={handleInterrupt}
          />
        </span>
      ) : null}
      {primaryButton}
    </div>
  );
}
