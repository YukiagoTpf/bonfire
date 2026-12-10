import { useId, useState } from "react";

import { meterLevel, percent, tokens } from "@/model/format";

import { Button } from "./Button";
import { cn } from "./cn";
import { Popover } from "./Popover";

const RADIUS = 5.5;
const CIRCUMFERENCE = 2 * Math.PI * RADIUS;

const RING_TONE = {
  normal: "text-secondary hover:text-text data-[popup-open]:text-text",
  warning: "text-warning",
  danger: "text-danger",
} as const;

const TEXT_TONE = {
  normal: "text-secondary",
  warning: "text-warning",
  danger: "text-danger",
} as const;

const BAR_TONE = {
  normal: "bg-secondary",
  warning: "bg-warning",
  danger: "bg-danger",
} as const;

export interface ContextRingProps {
  used: number;
  window: number;
  /** Whether the session's caps and device role allow compacting context (ui-guidelines 1.11). */
  canCompact?: boolean;
  /** Disabled while the agent works, offline, or already compacting. */
  compactDisabled?: boolean;
  compactDisabledReason?: string;
  /** The ring shows an indeterminate arc during a compact action. */
  compacting?: boolean;
  onCompact?: () => void | Promise<unknown>;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  side?: "top" | "bottom" | "left" | "right";
  align?: "start" | "center" | "end";
}

/** Popover body for context window usage and optional compact action. */
export function ContextPopoverContent({
  used,
  window,
  canCompact = false,
  compactDisabled = false,
  compactDisabledReason,
  onCompact,
}: Pick<ContextRingProps, "used" | "window" | "canCompact" | "compactDisabled" | "compactDisabledReason" | "onCompact">) {
  const reasonId = useId();
  const safeWindow = window > 0 ? window : 0;
  const fraction = safeWindow > 0 ? Math.max(0, Math.min(1, used / safeWindow)) : 0;
  const level = meterLevel(fraction);
  const pct = percent(fraction);
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-baseline justify-between gap-2">
        <span className="text-sm font-medium text-text">上下文</span>
        <span className={cn("text-sm font-medium tabular-nums", TEXT_TONE[level])}>{pct}</span>
      </div>
      <div className="flex flex-col gap-1.5">
        <div aria-hidden="true" className="h-1.5 w-full overflow-hidden rounded-full bg-control">
          <div
            className={cn("h-full rounded-full transition-[width,background-color] duration-base ease-standard", BAR_TONE[level])}
            style={{ width: `${Math.round(fraction * 100)}%` }}
          />
        </div>
        <p className="text-xs text-secondary tabular-nums">{`${tokens(used)} / ${tokens(safeWindow)}`}</p>
      </div>
      {canCompact ? (
        <>
          <Button
            size="sm"
            variant="secondary"
            disabled={compactDisabled}
            aria-describedby={compactDisabledReason ? reasonId : undefined}
            onClick={() => void onCompact?.()}
          >
            压缩上下文
          </Button>
          {compactDisabledReason ? <p id={reasonId} className="text-xs text-secondary">{compactDisabledReason}</p> : null}
        </>
      ) : null}
    </div>
  );
}

/**
 * Quiet context gauge pill showing a miniature track + filled arc alongside
 * its tabular percentage (`43%`) so it reads as context capacity, never as a
 * loading spinner. Clicking opens a Popover with token counts and optional
 * 「压缩上下文」.
 */
export function ContextRing({
  used,
  window,
  canCompact = false,
  compactDisabled = false,
  compactDisabledReason,
  compacting = false,
  onCompact,
  open: controlledOpen,
  defaultOpen = false,
  onOpenChange,
  side = "top",
  align = "start",
}: ContextRingProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen);
  const isControlled = controlledOpen !== undefined;
  const open = isControlled ? controlledOpen : uncontrolledOpen;
  const setOpen = (next: boolean) => {
    if (!isControlled) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };

  const safeWindow = window > 0 ? window : 0;
  const fraction = safeWindow > 0 ? Math.max(0, Math.min(1, used / safeWindow)) : 0;
  const level = meterLevel(fraction);
  const pct = percent(fraction);
  const label = `上下文 ${pct}`;
  const tooltip = `${label} · ${tokens(used)} / ${tokens(safeWindow)}`;
  const dashOffset = CIRCUMFERENCE * (1 - fraction);

  const handleCompact = () => {
    if (compactDisabled || compacting) return;
    setOpen(false);
    void onCompact?.();
  };

  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side={side}
      align={align}
      sideOffset={8}
      tooltip={tooltip}
      ariaLabel={label}
      focusPanel
      className="w-60 p-3"
      trigger={
        <button
          type="button"
          aria-label={label}
          aria-busy={compacting || undefined}
          data-context-ring={level}
          className={cn(
            "relative inline-flex h-ctl-sm shrink-0 cursor-pointer items-center gap-1 rounded-full px-1.5 outline-none select-none press hover:bg-hover active:bg-selected data-[popup-open]:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg pointer-coarse:after:absolute pointer-coarse:after:-inset-1",
            RING_TONE[level],
          )}
        >
          <svg viewBox="0 0 16 16" fill="none" aria-hidden="true" className="size-3.5 shrink-0">
            <circle cx="8" cy="8" r={RADIUS} className="fill-surface-sunken stroke-border-strong" strokeWidth="2.2" />
            {compacting ? (
              <>
                <circle
                  cx="8"
                  cy="8"
                  r={RADIUS}
                  stroke="currentColor"
                  strokeWidth="2.2"
                  strokeLinecap="round"
                  strokeDasharray={`${CIRCUMFERENCE * 0.28} ${CIRCUMFERENCE * 0.72}`}
                  className="motion-context-spin"
                />
                <circle cx="8" cy="8" r={RADIUS} stroke="currentColor" strokeWidth="2.2" strokeDasharray="2 2" className="hidden motion-reduce:inline" />
              </>
            ) : fraction > 0 ? (
              <circle
                cx="8"
                cy="8"
                r={RADIUS}
                stroke="currentColor"
                strokeWidth="2.2"
                strokeLinecap="butt"
                strokeDasharray={CIRCUMFERENCE}
                strokeDashoffset={dashOffset}
                transform="rotate(-90 8 8)"
                className="transition-[stroke-dashoffset,color] duration-base ease-standard"
              />
            ) : null}
          </svg>
          <span aria-hidden="true" className="text-xs leading-none font-medium tabular-nums">
            {pct}
          </span>
        </button>
      }
    >
      <ContextPopoverContent
        used={used}
        window={safeWindow}
        canCompact={canCompact}
        compactDisabled={compactDisabled || compacting}
        compactDisabledReason={compactDisabledReason}
        onCompact={handleCompact}
      />
    </Popover>
  );
}
