import { Popover as BasePopover } from "@base-ui/react/popover";
import { useRef, useState, type ReactElement, type ReactNode } from "react";

import { usePopupBack } from "./back";
import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";
import { Tooltip } from "./Tooltip";

installFocusModalityTracker();

export const popoverPanelClass =
  "relative max-w-popover rounded-lg border-hairline border-border bg-surface-raised p-4 text-sm text-text shadow-popover bevel-card outline-none";

export interface PopoverProps {
  /** Trigger element rendered via Base UI `render` prop (docs/web-ui.md section 4). Omit when anchoring programmatically via `anchor`. */
  trigger?: ReactElement;
  /** External anchor element (or getter) to position against when `trigger` is omitted. */
  anchor?: Element | null | (() => Element | null);
  /** Optional hover/focus tooltip shown on the trigger while the popover is closed. */
  tooltip?: string;
  /** Accessible name for the dialog popup when omitting a visible heading. */
  ariaLabel?: string;
  /** Focus the panel itself on open instead of its first button (for panels whose first button acts at once). */
  focusPanel?: boolean;
  /** Optional heading rendered inside the popup (`text-base font-medium`). */
  title?: ReactNode;
  /** Optional secondary description under the title. */
  description?: ReactNode;
  side?: "top" | "bottom" | "left" | "right";
  align?: "start" | "center" | "end";
  sideOffset?: number;
  collisionPadding?: number;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  modal?: boolean | "trap-focus";
  className?: string;
  children: ReactNode;
}

/**
 * Anchored popover built on Base UI Popover. Uses `motion-popup`, `shadow-popover`
 * and `max-w-popover` with no arrow.
 */
export function Popover({
  trigger,
  anchor,
  tooltip,
  ariaLabel,
  focusPanel = false,
  title,
  description,
  side = "bottom",
  align = "start",
  sideOffset = 6,
  collisionPadding = 8,
  open,
  defaultOpen,
  onOpenChange,
  modal = false,
  className,
  children,
}: PopoverProps) {
  const [shown, setShown] = useState(Boolean(defaultOpen));
  const isOpen = open ?? shown;
  const popup = usePopupBack(open, defaultOpen, (next) => {
    setShown(next);
    onOpenChange?.(next);
  });
  const panel = useRef<HTMLDivElement>(null);
  const triggerEl = trigger ? <BasePopover.Trigger render={trigger} /> : null;
  return (
    <BasePopover.Root
      open={open}
      defaultOpen={defaultOpen}
      {...popup}
      modal={modal}
    >
      {triggerEl ? (
        tooltip ? (
          <Tooltip label={tooltip} disabled={isOpen}>
            {triggerEl}
          </Tooltip>
        ) : (
          triggerEl
        )
      ) : null}
      <BasePopover.Portal>
        <BasePopover.Positioner
          anchor={trigger ? undefined : anchor}
          side={side}
          align={align}
          sideOffset={sideOffset}
          collisionPadding={collisionPadding}
          className="z-50 outline-none"
        >
          <BasePopover.Popup ref={panel} data-popover-popup="" initialFocus={focusPanel ? panel : undefined} aria-label={ariaLabel} className={cn(popoverPanelClass, "motion-popup", className)}>
            {title !== undefined || description !== undefined ? (
              <div className="mb-3 flex flex-col gap-0.5">
                {title !== undefined ? <BasePopover.Title className="text-base font-medium text-text">{title}</BasePopover.Title> : null}
                {description !== undefined ? (
                  <BasePopover.Description className="text-sm text-secondary">{description}</BasePopover.Description>
                ) : null}
              </div>
            ) : null}
            {children}
          </BasePopover.Popup>
        </BasePopover.Positioner>
      </BasePopover.Portal>
    </BasePopover.Root>
  );
}

/** Static visual preview of Popover surface for the primitive gallery. */
export function PopoverPreview({
  title,
  description,
  children,
}: {
  title?: ReactNode;
  description?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className={popoverPanelClass}>
      {title !== undefined || description !== undefined ? (
        <div className="mb-3 flex flex-col gap-0.5">
          {title !== undefined ? <div className="text-base font-medium text-text">{title}</div> : null}
          {description !== undefined ? <div className="text-sm text-secondary">{description}</div> : null}
        </div>
      ) : null}
      {children}
    </div>
  );
}

/** Closes the enclosing <Popover>; accepts a custom `render` element. */
export const PopoverClose = BasePopover.Close;
