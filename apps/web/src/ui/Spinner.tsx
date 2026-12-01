import { cva, type VariantProps } from "class-variance-authority";

const spinner = cva("inline-block shrink-0 animate-spin align-middle", {
  variants: {
    size: { sm: "size-3", md: "size-4", lg: "size-6" },
    tone: { current: "text-current", secondary: "text-secondary" },
  },
  defaultVariants: { size: "md", tone: "secondary" },
});

/**
 * Work in progress (ui-guidelines 5.2, 9.1): the only looping motion
 * allowed. Centred on the text's middle line, not its baseline (7.5).
 * `label` names it for screen readers; leave it out when the text next to
 * it already says what is happening.
 */
export function Spinner({ label, ...variants }: VariantProps<typeof spinner> & { label?: string }) {
  return (
    <svg
      viewBox="0 0 16 16"
      fill="none"
      role={label ? "status" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      data-essential-motion=""
      className={spinner(variants)}
    >
      <circle cx="8" cy="8" r="6" className="stroke-border-strong" strokeWidth="1.75" />
      <path d="M 8 2 A 6 6 0 0 1 14 8" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
    </svg>
  );
}
