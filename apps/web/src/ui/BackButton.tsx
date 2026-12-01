import { BackIcon } from "./icons";
import { cn } from "./cn";

export interface BackButtonProps {
  /** Visible truncated parent name rendered beside the back chevron. */
  label: string;
  /** Screen-reader label, e.g. "回到列表（acme-api）". Defaults to label. */
  ariaLabel?: string;
  onClick: () => void;
  /** Maximum width cap for long parent titles. */
  maxWidth?: "sm" | "md";
}

/**
 * Navigation back control inside layout H sub-screen headers.
 * Keeps compact `h-ctl-sm` chrome while expanding vertical touch target to 44 px (`--ctl-md`).
 */
export function BackButton({ label, ariaLabel, onClick, maxWidth = "md" }: BackButtonProps) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={ariaLabel ?? label}
      className={cn(
        "press relative flex h-ctl-sm min-w-ctl-md shrink-0 cursor-pointer items-center gap-1 rounded-md pr-2 pl-1 text-sm text-secondary outline-none select-none hover:bg-hover hover:text-text active:bg-selected focus-visible:outline-2 focus-visible:outline-focus pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1",
        maxWidth === "sm" ? "max-w-28" : "max-w-36",
      )}
    >
      <BackIcon className="size-4 shrink-0" />
      <span className="truncate">{label}</span>
    </button>
  );
}
