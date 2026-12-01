import { Menu as Base } from "@base-ui/react/menu";
import { cva } from "class-variance-authority";
import type { ReactNode } from "react";

import { ExpandIcon } from "./icons";

const pill = cva(
  // oxlint-disable-next-line bonfire/spacing-scale -- 10 px horizontal padding specified for compact ghost pill
  "relative inline-flex h-ctl-sm max-w-48 shrink-0 items-center gap-1 rounded-full px-2.5 text-sm whitespace-nowrap select-none",
  {
    variants: {
      tone: {
        default: "text-secondary",
        // Permission modes that let everything through (ui-guidelines 4.1).
        warning: "text-warning",
        // A meter at 95 % or more (4.1).
        danger: "text-danger",
      },
      interactive: {
        true: "cursor-pointer outline-none press hover:bg-hover data-[popup-open]:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1",
        false: "",
      },
      disabled: {
        true: "cursor-not-allowed opacity-50",
        false: "",
      },
    },
    compoundVariants: [
      {
        tone: "default",
        interactive: true,
        className: "hover:text-text data-[popup-open]:text-text",
      },
    ],
    defaultVariants: { tone: "default", interactive: false, disabled: false },
  },
);

/**
 * A setting's current value (model, effort, permission mode). With
 * `menu`, it opens the choices; without, it only shows the value: no
 * chevron, not a button (ui-guidelines 1.11).
 */
export function Pill({
  children,
  label,
  tone,
  menu,
  disabled = false,
  open,
  onOpenChange,
}: {
  children: ReactNode;
  /** What the value is, for screen readers: 「模型」. */
  label: string;
  tone?: "default" | "warning" | "danger";
  menu?: ReactNode;
  /** Can't change now (the agent works): grey but still shows (1.11). */
  disabled?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}) {
  if (!menu) {
    return (
      <span className={pill({ tone, interactive: false })} aria-label={`${label}：${String(children)}`}>
        <span className="truncate">{children}</span>
      </span>
    );
  }
  return (
    <Base.Root disabled={disabled} open={open} onOpenChange={onOpenChange}>
      <Base.Trigger
        className={pill({ tone, interactive: !disabled, disabled })}
        aria-label={`换${label}，现在是 ${String(children)}`}
      >
        <span className="truncate">{children}</span>
        <ExpandIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
      </Base.Trigger>
      <Base.Portal>
        <Base.Positioner side="top" align="start" sideOffset={6} className="z-50 outline-none">
          <Base.Popup className="group/menu max-h-80 min-w-48 max-w-80 overflow-y-auto rounded-lg border border-border bg-surface-raised p-1 text-sm text-text shadow-popover outline-none motion-popup">
            {menu}
          </Base.Popup>
        </Base.Positioner>
      </Base.Portal>
    </Base.Root>
  );
}

/**
 * Pills folded into one ctl-sm line for short screens: 「Opus 5.5 · high ·
 * auto · 上下文 76%」, each value in its pill's tone; the whole line opens
 * the pills (`onOpen`, usually a Sheet with them). On coarse pointers, an
 * invisible expansion keeps the touch target >= 44 px (2.1, 2.2).
 */
export function PillSummary({
  items,
  label,
  onOpen,
}: {
  items: ReadonlyArray<{ key: string; text: string; tone?: "default" | "warning" | "danger" }>;
  /** What opens, for screen readers: 「改模型、思考强度和权限模式」. */
  label: string;
  onOpen: () => void;
}) {
  const text = items.map((item) => item.text).join(" · ");
  return (
    <button
      type="button"
      onClick={onOpen}
      aria-label={`${label}，现在是 ${text}`}
      className="relative flex h-ctl-sm min-w-0 max-w-full cursor-pointer items-center gap-1 rounded-full px-2 text-sm text-secondary outline-none select-none press hover:bg-hover hover:text-text active:bg-selected focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1"
    >
      <span className="min-w-0 truncate">
        {items.map((item, i) => (
          <span key={item.key}>
            {i > 0 ? " · " : null}
            <span className={item.tone === "warning" ? "text-warning" : item.tone === "danger" ? "text-danger" : undefined}>{item.text}</span>
          </span>
        ))}
      </span>
      <ExpandIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
    </button>
  );
}
