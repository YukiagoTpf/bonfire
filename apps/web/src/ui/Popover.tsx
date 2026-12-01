import { Popover as BasePopover } from "@base-ui/react/popover";
import type { ReactElement, ReactNode } from "react";

import { cn } from "./cn";

export interface PopoverProps {
  /** Trigger element rendered via Base UI `render` prop (docs/web-ui.md section 4). */
  trigger: ReactElement;
  /** Optional heading rendered inside the popup (`text-sm font-medium`). */
  title?: ReactNode;
  /** Optional secondary description under the title. */
  description?: ReactNode;
  side?: "top" | "bottom" | "left" | "right";
  align?: "start" | "center" | "end";
  sideOffset?: number;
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
  title,
  description,
  side = "bottom",
  align = "start",
  sideOffset = 6,
  open,
  defaultOpen,
  onOpenChange,
  modal = false,
  className,
  children,
}: PopoverProps) {
  return (
    <BasePopover.Root
      open={open}
      defaultOpen={defaultOpen}
      onOpenChange={onOpenChange ? (next) => onOpenChange(next) : undefined}
      modal={modal}
    >
      <BasePopover.Trigger render={trigger} />
      <BasePopover.Portal>
        <BasePopover.Positioner side={side} align={align} sideOffset={sideOffset} className="z-50 outline-none">
          <BasePopover.Popup
            className={cn(
              "motion-popup max-w-popover rounded-lg border border-border bg-surface-raised p-3 text-sm text-text shadow-popover outline-none",
              className,
            )}
          >
            {title !== undefined || description !== undefined ? (
              <div className="mb-2 flex flex-col gap-0.5">
                {title !== undefined ? <BasePopover.Title className="text-sm font-medium text-text">{title}</BasePopover.Title> : null}
                {description !== undefined ? (
                  <BasePopover.Description className="text-xs text-secondary">{description}</BasePopover.Description>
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

/** Closes the enclosing <Popover>; accepts a custom `render` element. */
export const PopoverClose = BasePopover.Close;
