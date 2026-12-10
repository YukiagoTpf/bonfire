import { mergeProps } from "@base-ui/react/merge-props";
import { useRender } from "@base-ui/react/use-render";
import { cva, type VariantProps } from "class-variance-authority";

const badge = cva("inline-flex h-5 shrink-0 items-center gap-1 rounded-sm px-1.5 text-2xs font-medium whitespace-nowrap tabular-nums", {
  variants: {
    tone: {
      // Neutral is the default; state tones are reserved for real states (design-system 4.2).
      neutral: "bg-surface-sunken text-secondary",
      outline: "border-hairline border-border-input bg-surface-raised text-text shadow-xs",
      info: "bg-surface text-link ring-1 ring-inset ring-focus/35",
      warning: "bg-surface text-warning ring-1 ring-inset ring-warning/40",
      danger: "bg-surface text-danger ring-1 ring-inset ring-danger/35",
      success: "bg-new-tint text-new-text",
    },
  },
  defaultVariants: { tone: "neutral" },
});

export type BadgeTone = NonNullable<VariantProps<typeof badge>["tone"]>;

export type BadgeProps = useRender.ComponentProps<"span"> & VariantProps<typeof badge>;

/**
 * Compact inline status or metadata badge. Defaults to `neutral`; use `info`,
 * `warning`, `danger` or `success` only to convey real state (ui-guidelines 4.3).
 */
export function Badge({ tone, render, ...props }: BadgeProps) {
  return useRender({
    defaultTagName: "span",
    render,
    props: mergeProps<"span">({ className: badge({ tone }) }, props),
  });
}
