import { Tooltip as Base } from "@base-ui/react/tooltip";
import type { ReactElement, ReactNode } from "react";

import { installFocusModalityTracker, isPointerModality } from "./focusModality";

installFocusModalityTracker();

export const tooltipPanelClass =
  "max-w-64 rounded-md bg-ink px-2 py-1 text-xs text-on-ink tabular-nums shadow-popover";

/** Shares one hover delay among the tooltips under it; once per app. */
export function TooltipProvider({ children }: { children: ReactNode }) {
  return (
    <Base.Provider delay={400} closeDelay={0} timeout={400}>
      {children}
    </Base.Provider>
  );
}

// Elements the page focused itself (focusQuietly): no label pops up for a focus the user did not move.
const quiet = new WeakSet<EventTarget>();

/**
 * Moves the focus to `el` for the user (after the thing they were on went
 * away) without its tooltip showing: the label is for focus the user moved.
 * Their next focus there shows it as usual.
 */
export function focusQuietly(el: HTMLElement | null | undefined): void {
  if (!el) return;
  quiet.add(el);
  el.addEventListener("blur", () => quiet.delete(el), { once: true });
  el.focus();
}

/**
 * A short label on hover and keyboard focus, never on touch: anything a
 * touch user needs is visible or in the screen reader name. Replaces the
 * native title attribute (lint: bonfire/no-native-title).
 */
export function Tooltip({ label, disabled = false, children }: { label: string; disabled?: boolean; children: ReactElement }) {
  return (
    <Base.Root
      disabled={disabled}
      onOpenChange={(open, details) => {
        if (
          open &&
          details.reason === "trigger-focus" &&
          (isPointerModality() || (details.event.target && quiet.has(details.event.target)))
        ) {
          details.cancel();
        }
      }}
    >
      <Base.Trigger render={children} />
      <Base.Portal>
        <Base.Positioner sideOffset={6} className="z-50">
          <Base.Popup className={`${tooltipPanelClass} motion-popup data-[instant]:transition-none`}>
            {label}
          </Base.Popup>
        </Base.Positioner>
      </Base.Portal>
    </Base.Root>
  );
}

/** Static visual preview of Tooltip styling for the primitive gallery. */
export function TooltipPreview({ label }: { label: string }) {
  return <span className={`inline-block ${tooltipPanelClass}`}>{label}</span>;
}
