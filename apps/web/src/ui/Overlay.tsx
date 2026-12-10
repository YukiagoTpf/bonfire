/**
 * Unified overlay system for Dialog, ConfirmDialog, Lightbox, Command Palette,
 * and draggable Sheet / Drawer (design-system 3.6, 5.1, 5.2).
 *
 * Drawer swipe physics and backdrop progress pattern adapted from coss-ui
 * (https://github.com/cosscom/ui, packages/ui/src/components/drawer.tsx;
 * MIT License, Copyright (c) 2025 coss.com and Origin UI).
 */
import { Dialog as BaseDialog } from "@base-ui/react/dialog";
import { Drawer as BaseDrawer } from "@base-ui/react/drawer";
import { cva } from "class-variance-authority";
import { useEffect, useRef, useState, type ComponentProps, type ReactNode, type RefObject } from "react";

import { useBackHandler } from "./back";
import { cn } from "./cn";

export type OverlayInitialFocus = ComponentProps<typeof BaseDialog.Popup>["initialFocus"];
export type OverlayOpenInteraction = Parameters<Extract<OverlayInitialFocus, (...args: never) => unknown>>[0];
export type OverlayFocusResolver =
  | OverlayInitialFocus
  | ((openType: OverlayOpenInteraction, panel: HTMLElement | null) => HTMLElement | boolean | null | void);

const dialogPopup = cva("outline-none motion-dialog", {
  variants: {
    variant: {
      dialog:
        "fixed inset-0 z-50 m-auto h-fit max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-dialog overflow-y-auto rounded-xl border-hairline border-border bg-surface-raised p-6 shadow-dialog bevel-card",
      alert:
        "fixed inset-0 z-50 m-auto h-fit max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-dialog overflow-y-auto rounded-xl border-hairline border-border bg-surface-raised p-6 shadow-dialog bevel-card",
      palette:
        "fixed inset-x-0 top-24 z-50 mx-auto my-0 flex max-h-128 w-[calc(100%-2rem)] max-w-xl flex-col overflow-hidden rounded-xl border-hairline border-border bg-surface-raised p-0 text-text shadow-dialog bevel-card",
      lightbox:
        "pointer-events-none fixed inset-4 z-50 mx-auto flex max-w-5xl flex-col items-center",
    },
  },
  defaultVariants: { variant: "dialog" },
});

const dialogScrim = cva("fixed inset-0 z-50 motion-scrim", {
  variants: {
    variant: {
      dialog: "bg-scrim",
      alert: "bg-scrim",
      palette: "bg-scrim",
      lightbox: "bg-overlay/80",
    },
  },
  defaultVariants: { variant: "dialog" },
});

export type OverlayDialogVariant = "dialog" | "alert" | "palette" | "lightbox";

/**
 * Modal dialog overlay shared by ConfirmDialog, Lightbox, and Command Palette.
 * Handles backdrop scrim, Escape/back-button dismissal, focus trapping/restore,
 * and unified enter/exit motion.
 */
export function OverlayDialog({
  open,
  onOpenChange,
  variant = "dialog",
  dismissible = true,
  ariaLabel,
  initialFocus,
  finalFocus,
  onClosed,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  variant?: OverlayDialogVariant;
  /** When false (e.g. async confirm in progress), backdrop click, Escape and back gesture do not close. */
  dismissible?: boolean;
  ariaLabel?: string;
  initialFocus?: OverlayFocusResolver;
  finalFocus?: RefObject<HTMLElement | null>;
  onClosed?: () => void;
  children: ReactNode;
}) {
  const popupRef = useRef<HTMLDivElement>(null);
  useBackHandler(open, () => {
    if (dismissible) onOpenChange(false);
    return true;
  });

  const resolvedInitialFocus: OverlayInitialFocus =
    typeof initialFocus === "function"
      ? (openType) => initialFocus(openType, popupRef.current)
      : initialFocus;

  return (
    <BaseDialog.Root
      open={open}
      onOpenChange={(next) => {
        if (next || dismissible) onOpenChange(next);
      }}
      onOpenChangeComplete={onClosed ? (next) => { if (!next) onClosed(); } : undefined}
    >
      <BaseDialog.Portal>
        <BaseDialog.Backdrop className={dialogScrim({ variant })} />
        <BaseDialog.Popup
          ref={popupRef}
          role={variant === "alert" ? "alertdialog" : "dialog"}
          aria-label={ariaLabel}
          data-overlay={variant}
          initialFocus={resolvedInitialFocus}
          finalFocus={finalFocus}
          className={dialogPopup({ variant })}
        >
          {children}
        </BaseDialog.Popup>
      </BaseDialog.Portal>
    </BaseDialog.Root>
  );
}

export const OverlayTitle = BaseDialog.Title;
export const OverlayDescription = BaseDialog.Description;
export const OverlayClose = BaseDialog.Close;

function useIsWideViewport(): boolean {
  const [wide, setWide] = useState(() =>
    typeof window !== "undefined" && typeof window.matchMedia === "function"
      ? window.matchMedia("(min-width: 768px)").matches
      : false,
  );
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mql = window.matchMedia("(min-width: 768px)");
    const sync = () => setWide(mql.matches);
    sync();
    mql.addEventListener("change", sync);
    return () => mql.removeEventListener("change", sync);
  }, []);
  return wide;
}

/**
 * Draggable sheet / drawer overlay powered by Base UI Drawer.
 * - `side="auto"` (default): bottom sheet with pull-down touch drag-to-dismiss on
 *   narrow viewports (< 768 px), side sheet from the right on desktop (>= 768 px).
 * - `side="start"`: navigation drawer from the left with pull-left dismiss at all widths.
 */
export function OverlaySheet({
  open,
  onOpenChange,
  side = "auto",
  layout = "scroll",
  belowTitleBar = false,
  initialFocus,
  finalFocus,
  onClosed,
  header,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  side?: "auto" | "start";
  layout?: "scroll" | "fill";
  belowTitleBar?: boolean;
  initialFocus?: OverlayFocusResolver;
  finalFocus?: RefObject<HTMLElement | null>;
  onClosed?: () => void;
  header?: ReactNode;
  children: ReactNode;
}) {
  const popupRef = useRef<HTMLDivElement>(null);
  const wide = useIsWideViewport();
  useBackHandler(open, () => {
    onOpenChange(false);
    return true;
  });

  const resolvedSide: "bottom" | "end" | "start" =
    side === "start" ? "start" : wide ? "end" : "bottom";
  const swipeDirection =
    resolvedSide === "start" ? "left" : resolvedSide === "end" ? "right" : "down";

  const popupClass =
    side === "start"
      ? "fixed inset-y-0 left-0 z-40 flex w-80 max-w-full flex-col rounded-r-xl border-hairline border-border bg-surface-raised shadow-dialog bevel-card outline-none motion-sheet-start sheet-drag-start"
      : cn(
          "fixed inset-x-0 bottom-0 z-40 flex flex-col rounded-t-xl border-hairline border-border bg-surface-raised shadow-dialog bevel-card outline-none motion-sheet-bottom sheet-drag-y md:inset-y-0 md:right-0 md:left-auto md:h-auto md:max-h-none md:w-96 md:rounded-none md:rounded-l-xl md:motion-sheet-end md:sheet-drag-end",
          layout === "fill" ? "h-[85dvh] max-h-[85dvh]" : "max-h-[85dvh]",
        );

  const resolvedInitialFocus: OverlayInitialFocus =
    typeof initialFocus === "function"
      ? (openType) => initialFocus(openType, popupRef.current)
      : initialFocus;

  return (
    <BaseDrawer.Root
      open={open}
      onOpenChange={onOpenChange}
      onOpenChangeComplete={onClosed ? (next) => { if (!next) onClosed(); } : undefined}
      swipeDirection={swipeDirection}
    >
      <BaseDrawer.Portal>
        <BaseDrawer.Backdrop
          data-sheet-below-titlebar={belowTitleBar || undefined}
          className="fixed inset-0 z-40 bg-scrim motion-scrim sheet-scrim-progress"
        />
        <BaseDrawer.Viewport
          data-sheet-below-titlebar={belowTitleBar || undefined}
          className="pointer-events-none fixed inset-0 z-40"
        >
          <BaseDrawer.Popup
            ref={popupRef}
            data-overlay="sheet"
            data-sheet-side={resolvedSide}
            data-sheet-below-titlebar={belowTitleBar || undefined}
            initialFocus={resolvedInitialFocus}
            finalFocus={finalFocus}
            className={cn("pointer-events-auto", popupClass)}
          >
            {side === "auto" ? (
              <div
                aria-hidden
                data-sheet-grabber=""
                className="flex shrink-0 cursor-grab touch-none justify-center pt-2 pb-1 active:cursor-grabbing md:hidden"
              >
                <span className="h-1 w-9 rounded-full bg-border-strong" />
              </div>
            ) : null}
            {header}
            <BaseDrawer.Content
              className={
                layout === "fill"
                  ? "flex min-h-0 flex-1 flex-col overflow-y-auto p-4"
                  : "min-h-0 flex-1 overflow-y-auto p-4"
              }
            >
              {children}
            </BaseDrawer.Content>
          </BaseDrawer.Popup>
        </BaseDrawer.Viewport>
      </BaseDrawer.Portal>
    </BaseDrawer.Root>
  );
}

export const OverlaySheetTitle = BaseDrawer.Title;
export const OverlaySheetClose = BaseDrawer.Close;
