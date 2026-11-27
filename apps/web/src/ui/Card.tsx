import { cva, type VariantProps } from "class-variance-authority";
import type { ReactNode } from "react";

// Cards: radius 16, padding 16, colour only on a state's left bar
// (docs/layout.md 11.2). Never a card in a card (ui-guidelines 2.5).
// The content is a size container: under 16 rem of the reader's text it
// may wrap what it truncates otherwise (@max-3xs:, ui-guidelines 3.5).
const card = cva("relative overflow-hidden rounded-xl border bg-surface", {
  variants: {
    padding: { none: "", md: "p-4", sm: "p-3" },
    // 要你回答: a 3 px red bar on the left (docs/layout.md 11.2).
    // oxlint-disable-next-line bonfire/spacing-scale -- 20 px left inside a waiting card (16 plus the red bar): off the 2.4 scale; moving it changes the layout, so it waits for a decision
    accent: { none: "", waiting: "pl-5 before:absolute before:inset-y-0 before:left-0 before:w-[3px] before:bg-waiting" },
    selected: { true: "border-border-strong bg-selected", false: "border-border" },
    openable: { true: "transition-colors duration-fast hover:bg-hover", false: "" },
    // Lifted off the page by a soft shadow (layout H); flat by default.
    elevated: { true: "shadow-card", false: "" },
  },
  defaultVariants: { padding: "md", accent: "none", selected: false, openable: false, elevated: false },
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
}: Omit<VariantProps<typeof card>, "openable"> & {
  children: ReactNode;
  trailing?: ReactNode;
  footer?: ReactNode;
  onOpen?: () => void;
  label?: string;
}) {
  return (
    <div className={card({ padding, accent, selected, elevated, openable: Boolean(onOpen) })}>
      {onOpen ? (
        <button
          type="button"
          aria-label={label}
          aria-current={selected ? "true" : undefined}
          onClick={onOpen}
          className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-focus"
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
