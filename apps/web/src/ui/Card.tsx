/**
 * Tray & Card surface pairing (design-system 2.7, 3.6, 4.1).
 *
 * Tray + Card nesting and 1px specular top bevel craft adapted from coss-ui
 * (https://github.com/cosscom/ui, packages/ui/src/components/card.tsx;
 * MIT License, Copyright (c) 2025 coss.com and Origin UI).
 */
import { cva, type VariantProps } from "class-variance-authority";
import type { ReactNode } from "react";

import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";

installFocusModalityTracker();

/**
 * Soft neutral tray framing one or more surface <Card>s (design-system 2.7, 3.6).
 * Outer radius = card radius (12 px) + tray padding (6 px) = 18 px (`rounded-tray`).
 */
export function Tray({
  title,
  trailing,
  children,
  className,
}: {
  title?: ReactNode;
  trailing?: ReactNode;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div data-tray="" className={cn("flex flex-col gap-1.5 rounded-tray bg-tray p-1.5", className)}>
      {title !== undefined || trailing !== undefined ? (
        <div className="flex items-center justify-between gap-2 px-2 pt-0.5 pb-1 text-xs font-medium text-secondary">
          <div className="min-w-0 truncate">{title}</div>
          {trailing !== undefined ? <div className="shrink-0">{trailing}</div> : null}
        </div>
      ) : null}
      {children}
    </div>
  );
}

// Cards: radius 12, padding 16/12, 0.5px/1px hairline, 1px top highlight and soft
// ambient shadow (design-system 2.7, 3.6, 4.1). Never a card in a card (ui-guidelines 2.5).
// The content is a size container: under 16 rem of the reader's text it
// may wrap what it truncates otherwise (@max-3xs:, ui-guidelines 3.5).
const card = cva(
  "relative overflow-hidden rounded-lg border-hairline border-border bg-surface shadow-card bevel-card in-[[data-sunken]]:bg-bg",
  {
    variants: {
      padding: { none: "", md: "p-4", sm: "p-3" },
      // 要你回答: subtle red rim only, not a heavy red box (header dot + text carry the cue).
      accent: { none: "", waiting: "border-waiting/35" },
      selected: { true: "border-focus/55 ring-2 ring-focus/15", false: "" },
      // Elevated raises the card to the popover/floating step (e.g. standalone sign-in).
      elevated: { true: "bg-surface-raised shadow-card", false: "" },
    },
    defaultVariants: { padding: "md", accent: "none", selected: false, elevated: false },
  },
);

/**
 * A card. With `onOpen` the whole card opens something (2.3) and screen
 * readers hear one element named `label` (10.2); controls go in `trailing`
 * (beside the text, at its foot) or `footer` (a row below), which stay
 * clickable on their own.
 */
export function Card({
  children,
  trailing,
  footer,
  onOpen,
  label,
  padding,
  accent,
  selected,
  elevated,
}: VariantProps<typeof card> & {
  children: ReactNode;
  trailing?: ReactNode;
  footer?: ReactNode;
  onOpen?: () => void;
  label?: string;
}) {
  return (
    <div data-card="" className={cn(card({ padding, accent, selected, elevated }))}>
      {onOpen ? (
        <button
          type="button"
          aria-label={label}
          aria-current={selected ? "true" : undefined}
          onClick={onOpen}
          className="absolute inset-0 cursor-pointer transition-colors duration-fast ease-out outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        />
      ) : null}
      {trailing ? (
        // Large text in a narrow card: the controls go below the text (3.5).
        <div className="@container">
          <div className="flex items-end gap-3 @max-3xs:flex-col @max-3xs:items-stretch">
            <div className={onOpen ? "pointer-events-none relative min-w-0 flex-1" : "min-w-0 flex-1"}>{children}</div>
            <div className="relative z-10 shrink-0 self-end">{trailing}</div>
          </div>
        </div>
      ) : (
        <div className={onOpen ? "pointer-events-none relative @container" : "@container"}>{children}</div>
      )}
      {footer ? <div className="relative z-10 mt-3">{footer}</div> : null}
    </div>
  );
}
