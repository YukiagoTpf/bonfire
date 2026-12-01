import { Select as BaseSelect } from "@base-ui/react/select";
import { cva, type VariantProps } from "class-variance-authority";
import type { ReactNode } from "react";

import { cn } from "./cn";
import { mergeDescribedBy, useFieldContext } from "./Field";
import { DoneIcon, ExpandIcon } from "./icons";

const triggerStyles = cva(
  "inline-flex w-full cursor-pointer items-center justify-between gap-2 rounded-md border border-border bg-surface px-3 text-left text-text transition-colors duration-fast ease-out outline-none hover:border-border-strong focus-visible:border-focus/60 focus-visible:ring-3 focus-visible:ring-focus/15 focus-visible:outline-none data-[popup-open]:border-focus/60 data-[popup-open]:ring-3 data-[popup-open]:ring-focus/15 aria-[invalid=true]:border-danger/60 aria-[invalid=true]:ring-danger/15 data-[disabled]:cursor-not-allowed data-[disabled]:opacity-50",
  {
    variants: {
      size: {
        sm: "h-ctl-sm text-sm",
        md: "h-ctl-md text-base",
      },
    },
    defaultVariants: { size: "md" },
  },
);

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
 * Dropdown select built on Base UI Select. The trigger matches Input's chrome
 * with a trailing chevron; the popup matches Menu with right-aligned checks
 * and full keyboard navigation (ArrowUp/Down, Enter, Escape, typeahead).
 */
export function Select<T extends string = string>({
  value,
  defaultValue,
  onValueChange,
  options,
  items,
  placeholder = "请选择",
  size,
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
      onOpenChange={onOpenChange ? (next) => onOpenChange(next) : undefined}
    >
      <BaseSelect.Trigger
        id={resolvedId}
        aria-label={ariaLabel}
        aria-invalid={resolvedInvalid}
        aria-describedby={resolvedDescribedBy}
        className={cn(triggerStyles({ size }), className)}
      >
        <BaseSelect.Value placeholder={placeholder} className="min-w-0 flex-1 truncate data-[placeholder]:text-tertiary" />
        <BaseSelect.Icon className="flex shrink-0 items-center text-tertiary">
          <ExpandIcon aria-hidden className="size-3.5" />
        </BaseSelect.Icon>
      </BaseSelect.Trigger>
      <BaseSelect.Portal>
        <BaseSelect.Positioner side="bottom" align="start" sideOffset={4} alignItemWithTrigger={false} className="z-50 outline-none">
          <BaseSelect.Popup className="motion-popup max-h-80 min-w-48 max-w-popover overflow-y-auto rounded-lg border border-border bg-surface-raised p-1 text-text shadow-popover outline-none">
            <BaseSelect.List className="flex flex-col">
              {options
                ? options.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value} detail={opt.detail} disabled={opt.disabled}>
                      {opt.label}
                    </SelectItem>
                  ))
                : children}
            </BaseSelect.List>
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
      className="flex min-h-ctl-row cursor-default items-center gap-2 rounded-md px-2 py-1 text-sm text-text outline-none select-none data-[disabled]:cursor-not-allowed data-[disabled]:text-tertiary data-[highlighted]:bg-hover"
    >
      <span className="flex min-w-0 flex-1 flex-col">
        <BaseSelect.ItemText className="truncate">{children}</BaseSelect.ItemText>
        {detail ? <span className="truncate text-xs text-secondary">{detail}</span> : null}
      </span>
      <BaseSelect.ItemIndicator className="flex size-4 shrink-0 items-center justify-center text-ink">
        <DoneIcon aria-hidden className="size-3.5" />
      </BaseSelect.ItemIndicator>
    </BaseSelect.Item>
  );
}

export function SelectGroup({ label, children }: { label?: string; children: ReactNode }) {
  return (
    <BaseSelect.Group>
      {label ? <BaseSelect.GroupLabel className="px-2 pt-1.5 pb-1 text-xs text-secondary">{label}</BaseSelect.GroupLabel> : null}
      {children}
    </BaseSelect.Group>
  );
}

export function SelectSeparator() {
  return <BaseSelect.Separator className="mx-1 my-1 h-px bg-border" />;
}
