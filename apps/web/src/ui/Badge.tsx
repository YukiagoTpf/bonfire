import { mergeProps } from "@base-ui/react/merge-props";
import { useRender } from "@base-ui/react/use-render";
import { cva, type VariantProps } from "class-variance-authority";

const badge = cva("inline-flex h-5 shrink-0 items-center gap-1 rounded-sm px-1.5 text-2xs font-medium whitespace-nowrap tabular-nums", {
  variants: {
    tone: {
      // Neutral is the default; state tones are reserved for real states (ui-guidelines 4.3).
      neutral: "bg-surface-sunken text-secondary",
      info: "bg-bubble-out text-link",
      warning: "bg-working-tint text-working-text",
      danger: "bg-waiting-tint text-waiting-text",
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
