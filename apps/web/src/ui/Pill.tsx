import { Menu as Base } from "@base-ui/react/menu";
import { cva } from "class-variance-authority";
import { useRef, type ReactNode } from "react";

import { usePopupBack } from "./back";
import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";
import { ExpandIcon } from "./icons";
import { MenuHighlightPlane, useMenuHighlight } from "./MenuHighlight";

installFocusModalityTracker();

const pill = cva(
  "relative inline-flex h-ctl-sm shrink-0 items-center gap-1 rounded-full px-2 text-sm whitespace-nowrap select-none transition-colors duration-fast ease-out",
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
        true: "cursor-pointer outline-none press hover:bg-hover data-[popup-open]:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-1 focus-visible:ring-offset-bg pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1",
        false: "",
      },
      disabled: {
        true: "cursor-not-allowed data-[disabled]:opacity-45",
        false: "",
      },
      unclamped: {
        true: "max-w-full",
        false: "max-w-48",
      },
    },
    compoundVariants: [
      {
        tone: "default",
        interactive: true,
        className: "hover:text-text data-[popup-open]:text-text",
      },
    ],
    defaultVariants: { tone: "default", interactive: false, disabled: false, unclamped: false },
  },
);

function PillMenuPopup({ children, wide = false }: { children: ReactNode; wide?: boolean }) {
  const popupRef = useRef<HTMLDivElement>(null);
  const highlight = useMenuHighlight(popupRef);
  return (
    <Base.Popup
      ref={popupRef}
      className={cn(
        "group/menu relative overflow-y-auto rounded-lg border border-border bg-surface-raised p-1 text-sm text-text shadow-popover outline-none motion-popup",
        // Side-by-side columns (model, effort, permission): as wide as they need, never past the window.
        wide ? "max-h-[min(28rem,70dvh)] w-max max-w-[calc(100vw-1.5rem)] min-w-48" : "max-h-80 min-w-48 max-w-80",
      )}
    >
      <MenuHighlightPlane rect={highlight} />
      {children}
    </Base.Popup>
  );
}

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
  unclamped = false,
  open,
  onOpenChange,
  wide = false,
}: {
  children: ReactNode;
  /** What the value is, for screen readers: 「模型」. */
  label: string;
  tone?: "default" | "warning" | "danger";
  menu?: ReactNode;
  /** Can't change now (the agent works): grey but still shows (1.11). */
  disabled?: boolean;
  /** Allow full container width instead of clamping at 192 px when inside a wrapping pill row. */
  unclamped?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** The menu lays out columns side by side (the model pill's model, effort and permission). */
  wide?: boolean;
}) {
  const popup = usePopupBack(menu ? open : false, false, onOpenChange);
  if (!menu) {
    return (
      <span className={pill({ tone, interactive: false, unclamped })} aria-label={`${label}：${String(children)}`}>
        <span className="truncate">{children}</span>
      </span>
    );
  }
  return (
    <Base.Root disabled={disabled} open={open} {...popup}>
      <Base.Trigger
        className={pill({ tone, interactive: !disabled, disabled, unclamped })}
        aria-label={`换${label}，现在是 ${String(children)}`}
      >
        <span className="truncate">{children}</span>
        <ExpandIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
      </Base.Trigger>
      <Base.Portal>
        <Base.Positioner side="top" align="start" sideOffset={6} className="z-50 outline-none">
          <PillMenuPopup wide={wide}>{menu}</PillMenuPopup>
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
      className="relative flex h-ctl-sm min-w-0 max-w-full cursor-pointer items-center gap-1 rounded-full px-2 text-sm text-secondary outline-none transition-colors duration-fast ease-out select-none press hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-1 focus-visible:ring-offset-bg pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1"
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
