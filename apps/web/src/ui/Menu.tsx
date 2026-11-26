import { Menu as Base } from "@base-ui/react/menu";
import { cva } from "class-variance-authority";
import type { ReactElement, ReactNode } from "react";

import { DoneIcon, type Icon } from "./icons";

/**
 * A "⋯" or a pill's choices. The long-press menu and the "⋯" menu of the
 * same thing hold the same items (ui-guidelines 7.2). Dangerous items go
 * last, in red (1.5).
 */
export function Menu({
  trigger,
  children,
  align = "end",
  side = "bottom",
}: {
  /** Usually <IconButton icon={MoreIcon} label="…的更多操作" noTooltip />. */
  trigger: ReactElement;
  children: ReactNode;
  align?: "start" | "center" | "end";
  side?: "top" | "bottom";
}) {
  return (
    <Base.Root>
      <Base.Trigger render={trigger} />
      <Base.Portal>
        <Base.Positioner align={align} side={side} sideOffset={4} className="z-50 outline-none">
          <Base.Popup className="min-w-48 max-w-80 origin-[var(--transform-origin)] rounded-lg border border-border bg-surface-raised p-1 text-sm text-text shadow-lg outline-none transition-[opacity,scale] duration-fast data-[ending-style]:scale-95 data-[ending-style]:opacity-0 data-[starting-style]:scale-95 data-[starting-style]:opacity-0">
            {children}
          </Base.Popup>
        </Base.Positioner>
      </Base.Portal>
    </Base.Root>
  );
}

const item = cva(
  "flex min-h-8 cursor-default items-center gap-2 rounded-md px-2 py-1.5 outline-none select-none pointer-coarse:min-h-11 data-[disabled]:cursor-not-allowed data-[disabled]:text-tertiary data-[highlighted]:bg-hover [&_svg]:size-4 [&_svg]:shrink-0",
  {
    variants: {
      tone: { default: "text-text [&_svg]:text-secondary", danger: "text-danger [&_svg]:text-danger" },
    },
    defaultVariants: { tone: "default" },
  },
);

export function MenuItem({
  icon: IconGlyph,
  danger = false,
  disabled = false,
  detail,
  onSelect,
  children,
}: {
  icon?: Icon;
  danger?: boolean;
  /** Can't right now (the agent is working): grey (ui-guidelines 1.11). */
  disabled?: boolean;
  /** A secondary word after it: 「推荐」, what a choice means. */
  detail?: string;
  onSelect?: () => void;
  children: ReactNode;
}) {
  return (
    <Base.Item className={item({ tone: danger ? "danger" : "default" })} disabled={disabled} onClick={onSelect}>
      {IconGlyph ? <IconGlyph aria-hidden /> : null}
      <span className="min-w-0 flex-1 truncate">{children}</span>
      {detail ? <span className="shrink-0 text-xs text-secondary">{detail}</span> : null}
    </Base.Item>
  );
}

export function MenuSeparator() {
  return <Base.Separator className="mx-1 my-1 h-px bg-border" />;
}

export function MenuLabel({ children }: { children: ReactNode }) {
  return <div className="px-2 pt-1.5 pb-1 text-xs text-secondary">{children}</div>;
}

/** One choice among several (a model, an effort, a permission mode). */
export function MenuChoices<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label?: string;
  value: T;
  options: ReadonlyArray<{ value: T; label: string; detail?: string; warning?: boolean }>;
  onChange: (value: T) => void;
}) {
  return (
    <Base.RadioGroup value={value} onValueChange={(next) => onChange(next as T)}>
      {label ? <Base.GroupLabel className="px-2 pt-1.5 pb-1 text-xs text-secondary">{label}</Base.GroupLabel> : null}
      {options.map((option) => (
        <Base.RadioItem key={option.value} value={option.value} className={item({ tone: "default" })}>
          <span className="flex size-4 items-center justify-center">
            <Base.RadioItemIndicator>
              <DoneIcon aria-hidden />
            </Base.RadioItemIndicator>
          </span>
          <span className="flex min-w-0 flex-1 flex-col">
            <span className={option.warning ? "truncate text-warning" : "truncate"}>{option.label}</span>
            {option.detail ? <span className="truncate text-xs text-secondary">{option.detail}</span> : null}
          </span>
        </Base.RadioItem>
      ))}
    </Base.RadioGroup>
  );
}
