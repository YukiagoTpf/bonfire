import { cva, type VariantProps } from "class-variance-authority";
import type { ReactNode } from "react";

import { cn } from "./cn";

// Cards: radius 12, padding 16/12, border + shadow-card (docs/web-ui.md 3.2).
// Never a card in a card (ui-guidelines 2.5).
// The content is a size container: under 16 rem of the reader's text it
// may wrap what it truncates otherwise (@max-3xs:, ui-guidelines 3.5).
const card = cva("relative overflow-hidden rounded-lg border border-border bg-surface", {
  variants: {
    padding: { none: "", md: "p-4", sm: "p-3" },
    // 要你回答: waiting border + subtle ring (no clipped side bar; inner icon/text keeps the non-color cue).
    accent: { none: "", waiting: "border-waiting/50 ring-3 ring-waiting/15" },
    selected: { true: "border-focus/60 ring-3 ring-focus/10", false: "" },
    // Lifted off the page by a soft shadow (docs/web-ui.md 3.2).
    elevated: { true: "shadow-card", false: "" },
  },
  defaultVariants: { padding: "md", accent: "none", selected: false, elevated: true },
});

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
          className="absolute inset-0 cursor-pointer transition-colors duration-fast outline-none hover:bg-hover active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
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
