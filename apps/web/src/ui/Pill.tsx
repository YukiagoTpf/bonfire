import { Menu as Base } from "@base-ui/react/menu";
import { cva } from "class-variance-authority";
import type { ReactNode } from "react";

import { ExpandIcon } from "./icons";

const pill = cva(
  // oxlint-disable-next-line bonfire/spacing-scale -- 10 px inside a pill: off the 2.4 scale; moving it changes the layout, so it waits for a decision
  "inline-flex h-7 max-w-48 shrink-0 items-center gap-1 rounded-full border px-2.5 text-xs whitespace-nowrap select-none pointer-coarse:h-9",
  {
    variants: {
      tone: {
        default: "border-border bg-surface text-text",
        // Permission modes that let everything through (ui-guidelines 4.1).
        warning: "border-warning/40 bg-surface text-warning",
        // A meter at 95 % or more (4.1).
        danger: "border-danger/40 bg-surface text-danger",
      },
      interactive: {
        true: "cursor-pointer outline-none hover:bg-hover data-[popup-open]:bg-hover",
        false: "",
      },
    },
    defaultVariants: { tone: "default", interactive: false },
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
}: {
  children: ReactNode;
  /** What the value is, for screen readers: 「模型」. */
  label: string;
  tone?: "default" | "warning" | "danger";
  menu?: ReactNode;
  /** Can't change now (the agent works): grey but still shows (1.11). */
  disabled?: boolean;
}) {
  if (!menu) {
    return (
      <span className={pill({ tone, interactive: false })} aria-label={`${label}：${String(children)}`}>
        <span className="truncate">{children}</span>
      </span>
    );
  }
  return (
    <Base.Root disabled={disabled}>
      <Base.Trigger className={pill({ tone, interactive: !disabled })} aria-label={`换${label}，现在是 ${String(children)}`}>
        <span className="truncate">{children}</span>
        <ExpandIcon aria-hidden className="size-3 shrink-0 text-tertiary" />
      </Base.Trigger>
      <Base.Portal>
        <Base.Positioner side="top" align="start" sideOffset={6} className="z-50 outline-none">
          <Base.Popup className="min-w-48 max-w-80 rounded-lg border border-border bg-surface-raised p-1 text-sm text-text shadow-lg outline-none transition-opacity duration-fast data-[ending-style]:opacity-0 data-[starting-style]:opacity-0">
            {menu}
          </Base.Popup>
        </Base.Positioner>
      </Base.Portal>
    </Base.Root>
  );
}
