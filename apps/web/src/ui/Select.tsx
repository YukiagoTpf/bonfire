import { Select as BaseSelect } from "@base-ui/react/select";
import { cva, type VariantProps } from "class-variance-authority";
import { useRef, type ReactNode } from "react";

import { usePopupBack } from "./back";
import { cn } from "./cn";
import { mergeDescribedBy, useFieldContext } from "./Field";
import { installFocusModalityTracker } from "./focusModality";
import { DoneIcon, ExpandIcon } from "./icons";
import { MenuHighlightPlane, useMenuHighlight } from "./MenuHighlight";

installFocusModalityTracker();

const triggerStyles = cva(
  "inline-flex w-full cursor-pointer items-center justify-between gap-2 rounded-md border-hairline border-border-input bg-surface px-3 text-left text-text transition-[border-color,box-shadow,background-color] duration-fast ease-out outline-none hover:border-border-strong focus-visible:border-focus/55 focus-visible:ring-2 focus-visible:ring-focus/25 focus-visible:outline-none data-[popup-open]:border-border-strong data-[popup-open]:ring-2 data-[popup-open]:ring-focus/20 aria-[invalid=true]:border-danger/60 aria-[invalid=true]:ring-2 aria-[invalid=true]:ring-danger/20 data-[disabled]:cursor-not-allowed data-[disabled]:text-disabled",
  {
    variants: {
      size: {
        sm: "h-ctl-md text-sm",
        md: "h-ctl-lg text-base",
      },
      variant: {
        outline: "border-border-input bg-surface shadow-xs hover:border-border-strong",
        filled: "border-transparent bg-surface-sunken hover:bg-hover focus-visible:bg-surface data-[popup-open]:bg-surface",
      },
      previewState: {
        rest: "",
        hover: "border-border-strong",
        focus: "border-focus/55 ring-2 ring-focus/25",
      },
    },
    defaultVariants: { size: "md", variant: "outline", previewState: "rest" },
  },
);

function SelectPopupList({ children }: { children: ReactNode }) {
  const listRef = useRef<HTMLDivElement>(null);
  const highlight = useMenuHighlight(listRef);
  return (
    <BaseSelect.List ref={listRef} className="group/menu relative flex flex-col">
      <MenuHighlightPlane rect={highlight} inset="0" />
      {children}
    </BaseSelect.List>
  );
}

export interface SelectOption<T extends string = string> {
  value: T;
  label: string;
  detail?: string;
  disabled?: boolean;
}

export type SelectProps<T extends string = string> = VariantProps<typeof triggerStyles> & {
  value?: T | null;
  defaultValue?: T | null;
  onValueChange?: (value: T) => void;
  /** Convenience option list; alternatively pass <SelectItem> children directly. */
  options?: ReadonlyArray<SelectOption<T>>;
  /** Optional value -> display label map when composing <SelectItem> children directly. */
  items?: Record<string, ReactNode>;
  placeholder?: string;
  disabled?: boolean;
  required?: boolean;
  readOnly?: boolean;
  name?: string;
  id?: string;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  "aria-label"?: string;
  "aria-invalid"?: boolean;
  "aria-describedby"?: string;
  className?: string;
  children?: ReactNode;
};

/**
 * Dropdown select built on Base UI Select. The trigger is 36 px (md) / 32 px (sm)
 * with a soft 2 px focus ring; the popup matches Menu (radius 12, 4 px padding,
 * 32 px rows radius 8, gliding highlight, right-aligned tertiary checkmark).
 */
export function Select<T extends string = string>({
  value,
  defaultValue,
  onValueChange,
  options,
  items,
  placeholder = "请选择",
  size,
  variant,
  previewState,
  disabled,
  required,
  readOnly,
  name,
  id,
  open,
  defaultOpen,
  onOpenChange,
  "aria-label": ariaLabel,
  "aria-invalid": ariaInvalid,
  "aria-describedby": ariaDescribedBy,
  className,
  children,
}: SelectProps<T>) {
  const popup = usePopupBack(open, defaultOpen, onOpenChange);
  const field = useFieldContext();
  const resolvedId = id ?? field?.id;
  const resolvedDisabled = disabled ?? field?.disabled ?? false;
  const resolvedRequired = required ?? field?.required ?? false;
  const resolvedInvalid = ariaInvalid ?? (field?.invalid ? true : undefined);
  const resolvedDescribedBy = mergeDescribedBy(field?.describedBy, ariaDescribedBy);

  const itemsMap = options ? Object.fromEntries(options.map((opt) => [opt.value, opt.label])) : items;

  return (
    <BaseSelect.Root
      value={value}
      defaultValue={defaultValue}
      onValueChange={
        onValueChange
          ? (next) => {
              if (next !== null && next !== undefined) onValueChange(next as T);
            }
          : undefined
      }
      items={itemsMap}
      disabled={resolvedDisabled}
      required={resolvedRequired}
      readOnly={readOnly}
      name={name}
      open={open}
      defaultOpen={defaultOpen}
      {...popup}
    >
      <BaseSelect.Trigger
        id={resolvedId}
        aria-label={ariaLabel}
        aria-invalid={resolvedInvalid}
        aria-describedby={resolvedDescribedBy}
        className={cn(triggerStyles({ size, variant, previewState }), className)}
      >
        <BaseSelect.Value placeholder={placeholder} className="min-w-0 flex-1 truncate data-[placeholder]:text-placeholder" />
        <BaseSelect.Icon className="flex shrink-0 items-center text-tertiary">
          <ExpandIcon aria-hidden className="size-4" />
        </BaseSelect.Icon>
      </BaseSelect.Trigger>
      <BaseSelect.Portal>
        <BaseSelect.Positioner side="bottom" align="start" sideOffset={6} alignItemWithTrigger={false} className="z-50 outline-none">
          <BaseSelect.Popup className="motion-popup relative max-h-80 min-w-48 max-w-popover overflow-y-auto rounded-lg border-hairline border-border bg-surface-raised p-1 text-text shadow-popover bevel-card outline-none">
            <SelectPopupList>
              {options
                ? options.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value} detail={opt.detail} disabled={opt.disabled}>
                      {opt.label}
                    </SelectItem>
                  ))
                : children}
            </SelectPopupList>
          </BaseSelect.Popup>
        </BaseSelect.Positioner>
      </BaseSelect.Portal>
    </BaseSelect.Root>
  );
}

export function SelectItem({
  value,
  detail,
  disabled = false,
  children,
}: {
  value: string;
  detail?: string;
  disabled?: boolean;
  children: ReactNode;
}) {
  return (
    <BaseSelect.Item
      value={value}
      disabled={disabled}
      className="relative z-10 flex min-h-ctl-md cursor-default items-center gap-2 rounded-md px-2 py-1 text-sm text-text transition-colors duration-instant outline-none select-none data-[disabled]:cursor-not-allowed data-[disabled]:text-disabled data-[highlighted]:bg-hover group-data-[glide]/menu:data-[highlighted]:bg-transparent"
    >
      <span className="flex min-w-0 flex-1 flex-col">
        <BaseSelect.ItemText className="truncate">{children}</BaseSelect.ItemText>
        {detail ? <span className="truncate text-xs text-tertiary">{detail}</span> : null}
      </span>
      <BaseSelect.ItemIndicator className="flex size-4 shrink-0 items-center justify-center text-tertiary">
        <DoneIcon aria-hidden className="size-3.5" />
      </BaseSelect.ItemIndicator>
    </BaseSelect.Item>
  );
}

export function SelectGroup({ label, children }: { label?: string; children: ReactNode }) {
  return (
    <BaseSelect.Group className="relative z-10">
      {label ? <BaseSelect.GroupLabel className="px-2 pt-1.5 pb-1 text-xs font-medium text-tertiary">{label}</BaseSelect.GroupLabel> : null}
      {children}
    </BaseSelect.Group>
  );
}

export function SelectSeparator() {
  return <BaseSelect.Separator className="relative z-10 -mx-1 my-1 h-px bg-border" />;
}
