import { ContextMenu as BaseContext } from "@base-ui/react/context-menu";
import { Menu as Base } from "@base-ui/react/menu";
import { cva } from "class-variance-authority";
import { useRef, type ReactElement, type ReactNode } from "react";

import { usePopupBack } from "./back";
import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";
import { DoneIcon, type Icon } from "./icons";
import { MenuHighlightPlane, useMenuHighlight } from "./MenuHighlight";

installFocusModalityTracker();

export const menuPanelClass =
  "group/menu relative min-w-48 max-w-80 rounded-lg border-hairline border-border bg-surface-raised p-1 text-sm text-text shadow-popover bevel-card outline-none";

function MenuSurface({ children }: { children: ReactNode }) {
  const popupRef = useRef<HTMLDivElement>(null);
  const highlight = useMenuHighlight(popupRef);
  return (
    <Base.Popup ref={popupRef} className={cn(menuPanelClass, "motion-popup")}>
      <MenuHighlightPlane rect={highlight} />
      {children}
    </Base.Popup>
  );
}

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
  const popup = usePopupBack();
  return (
    <Base.Root {...popup}>
      <Base.Trigger render={trigger} />
      <Base.Portal>
        <Base.Positioner align={align} side={side} sideOffset={6} className="z-50 outline-none">
          <MenuSurface>{children}</MenuSurface>
        </Base.Positioner>
      </Base.Portal>
    </Base.Root>
  );
}

/**
 * Context menu opened by right-click or touch long-press (ui-guidelines 7.2).
 * Reuses MenuItem / MenuSeparator and the shared MenuSurface chrome.
 */
export function ContextMenu({
  trigger,
  children,
  disabled = false,
}: {
  trigger: ReactElement;
  children: ReactNode;
  disabled?: boolean;
}) {
  const popup = usePopupBack();
  return (
    <BaseContext.Root {...popup} disabled={disabled}>
      <BaseContext.Trigger render={trigger} />
      <BaseContext.Portal>
        <BaseContext.Positioner className="z-50 outline-none">
          <MenuSurface>{children}</MenuSurface>
        </BaseContext.Positioner>
      </BaseContext.Portal>
    </BaseContext.Root>
  );
}

const item = cva(
  "relative z-10 flex min-h-ctl-md cursor-default items-center gap-2 rounded-md px-2 py-1 text-sm transition-colors duration-instant outline-none select-none data-[disabled]:cursor-not-allowed data-[disabled]:text-disabled data-[highlighted]:bg-hover group-data-[glide]/menu:data-[highlighted]:bg-transparent [&_svg]:size-4 [&_svg]:shrink-0",
  {
    variants: {
      tone: {
        default: "text-text [&_svg]:text-secondary data-[highlighted]:[&_svg]:text-text data-[disabled]:[&_svg]:text-disabled",
        danger: "text-danger [&_svg]:text-danger data-[disabled]:[&_svg]:text-disabled",
      },
    },
    defaultVariants: { tone: "default" },
  },
);

export function MenuItem({
  icon: IconGlyph,
  inset = false,
  danger = false,
  disabled = false,
  detail,
  shortcut,
  onSelect,
  children,
}: {
  icon?: Icon;
  /** Reserve the leading icon slot even when no other item in the menu has an icon. */
  inset?: boolean;
  danger?: boolean;
  /** Can't right now (the agent is working): grey (ui-guidelines 1.11). */
  disabled?: boolean;
  /** A secondary word after it: 「推荐」, what a choice means. */
  detail?: string;
  /** Right-aligned keyboard shortcut hint in tertiary monospace. */
  shortcut?: string;
  onSelect?: () => void;
  children: ReactNode;
}) {
  return (
    <Base.Item className={item({ tone: danger ? "danger" : "default" })} disabled={disabled} onClick={onSelect}>
      {IconGlyph ? (
        <span data-menu-icon="" className="inline-flex size-4 shrink-0 items-center justify-center">
          <IconGlyph aria-hidden />
        </span>
      ) : (
        <span
          aria-hidden
          className={cn("size-4 shrink-0", inset ? "inline-flex" : "hidden group-has-[[data-menu-icon]]/menu:inline-flex")}
        />
      )}
      <span className="min-w-0 flex-1 truncate">{children}</span>
      {detail ? <span className="shrink-0 text-xs text-tertiary tabular-nums">{detail}</span> : null}
      {shortcut ? <span className="shrink-0 font-mono text-xs text-tertiary">{shortcut}</span> : null}
    </Base.Item>
  );
}

export function MenuSeparator() {
  return <Base.Separator className="relative z-10 -mx-1 my-1 h-px bg-border" />;
}

export function MenuLabel({ children }: { children: ReactNode }) {
  return <div className="relative z-10 px-2 pt-1.5 pb-1 text-xs font-medium text-tertiary">{children}</div>;
}

/** One choice among several (a model, an effort, a permission mode). */
export function MenuChoices<T extends string>({
  label,
  value,
  options,
  onChange,
  disabled = false,
  note,
}: {
  label?: string;
  value: T;
  options: ReadonlyArray<{ value: T; label: string; detail?: string; warning?: boolean }>;
  onChange: (value: T) => void;
  /** Shown but not pickable now (the agent works): the choices stay readable (1.11). */
  disabled?: boolean;
  /** One quiet line under the label: why the choices are greyed. */
  note?: string;
}) {
  return (
    <Base.RadioGroup value={value} disabled={disabled} onValueChange={(next) => onChange(next as T)}>
      {label ? <Base.GroupLabel className="relative z-10 px-2 pt-1.5 pb-1 text-xs font-medium text-tertiary">{label}</Base.GroupLabel> : null}
      {note ? <div className="relative z-10 px-2 pb-1 text-xs text-tertiary">{note}</div> : null}
      {options.map((option) => (
        <Base.RadioItem key={option.value} value={option.value} disabled={disabled} className={item({ tone: "default" })}>
          <span
            aria-hidden
            className="hidden size-4 shrink-0 group-has-[[data-menu-icon]]/menu:inline-flex"
          />
          <span className="flex min-w-0 flex-1 flex-col">
            <span className={option.warning ? "truncate text-warning" : "truncate"}>{option.label}</span>
            {option.detail ? <span className="truncate text-xs text-tertiary">{option.detail}</span> : null}
          </span>
          <Base.RadioItemIndicator className="flex size-4 shrink-0 items-center justify-center text-tertiary">
            <DoneIcon aria-hidden className="size-3.5" />
          </Base.RadioItemIndicator>
        </Base.RadioItem>
      ))}
    </Base.RadioGroup>
  );
}

/** Static visual preview of an open Menu panel for the primitive gallery. */
export function MenuPreview({
  label,
  items,
}: {
  label?: string;
  items: ReadonlyArray<
    | { kind: "item"; label: string; icon?: Icon; detail?: string; shortcut?: string; checked?: boolean; highlighted?: boolean; danger?: boolean; disabled?: boolean }
    | { kind: "separator"; id?: string }
  >;
}) {
  const hasIcons = items.some((entry) => entry.kind === "item" && Boolean(entry.icon));
  return (
    <div className={menuPanelClass}>
      {label ? <div className="px-2 pt-1.5 pb-1 text-xs font-medium text-tertiary">{label}</div> : null}
      {items.map((entry, idx) =>
        entry.kind === "separator" ? (
          <div key={entry.id ?? `sep-before-${items[idx + 1]?.kind === "item" ? (items[idx + 1] as { label: string }).label : "end"}`} className="-mx-1 my-1 h-px bg-border" />
        ) : (
          <div
            key={entry.label}
            className={cn(
              "flex min-h-ctl-md items-center gap-2 rounded-md px-2 py-1 text-sm select-none",
              entry.disabled ? "text-tertiary" : entry.danger ? "text-danger" : "text-text",
              entry.highlighted && "bg-hover",
            )}
          >
            {entry.icon ? (
              <span className={cn("inline-flex size-4 shrink-0 items-center justify-center", entry.danger ? "text-danger" : entry.disabled ? "text-tertiary" : "text-secondary")}>
                <entry.icon aria-hidden className="size-4" />
              </span>
            ) : hasIcons ? (
              <span aria-hidden className="inline-flex size-4 shrink-0" />
            ) : null}
            <span className="min-w-0 flex-1 truncate">{entry.label}</span>
            {entry.detail ? <span className="shrink-0 text-xs text-tertiary tabular-nums">{entry.detail}</span> : null}
            {entry.shortcut ? <span className="shrink-0 font-mono text-xs text-tertiary">{entry.shortcut}</span> : null}
            {entry.checked ? <DoneIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" /> : null}
          </div>
        ),
      )}
    </div>
  );
}
