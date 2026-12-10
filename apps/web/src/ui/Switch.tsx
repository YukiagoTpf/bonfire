import { Switch as BaseSwitch } from "@base-ui/react/switch";
import type { ReactNode } from "react";

import { cn } from "./cn";
import { mergeDescribedBy, useFieldContext } from "./Field";
import { installFocusModalityTracker } from "./focusModality";

installFocusModalityTracker();

export interface SwitchProps {
  checked?: boolean;
  defaultChecked?: boolean;
  onCheckedChange?: (checked: boolean) => void;
  disabled?: boolean;
  required?: boolean;
  readOnly?: boolean;
  name?: string;
  value?: string;
  id?: string;
  /** Optional label paired with the switch; clicking it toggles the switch. */
  label?: ReactNode;
  /** Optional secondary description beneath the label. */
  description?: ReactNode;
  "aria-label"?: string;
  "aria-describedby"?: string;
  className?: string;
}

/**
 * Toggle switch built on Base UI Switch. Track transitions smoothly to ink
 * when checked; thumb travels with ease-spring and widens by 2 px while
 * pressed. Coarse pointers get a 44 px vertical hit area.
 */
export function Switch({
  checked,
  defaultChecked,
  onCheckedChange,
  disabled,
  required,
  readOnly,
  name,
  value,
  id,
  label,
  description,
  "aria-label": ariaLabel,
  "aria-describedby": ariaDescribedBy,
  className,
}: SwitchProps) {
  const field = useFieldContext();
  const resolvedDisabled = disabled ?? field?.disabled ?? false;
  const resolvedRequired = required ?? field?.required ?? false;
  const resolvedDescribedBy = mergeDescribedBy(field?.describedBy, ariaDescribedBy);

  const track = (
    <BaseSwitch.Root
      id={id ?? (label ? undefined : field?.id)}
      name={name}
      value={value}
      checked={checked}
      defaultChecked={defaultChecked}
      onCheckedChange={onCheckedChange ? (next) => onCheckedChange(next) : undefined}
      disabled={resolvedDisabled}
      required={resolvedRequired}
      readOnly={readOnly}
      aria-label={ariaLabel}
      aria-describedby={resolvedDescribedBy}
      className={cn(
        "group/switch relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full bg-border-strong p-0.5 transition-colors duration-fast ease-out outline-none hover:bg-control-pressed focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg data-[checked]:bg-ink data-[checked]:hover:bg-ink-hover data-[disabled]:cursor-not-allowed data-[disabled]:opacity-45 pointer-coarse:before:absolute pointer-coarse:before:-inset-x-1 pointer-coarse:before:-inset-y-3",
        !label && className,
      )}
    >
      <BaseSwitch.Thumb className="block size-4 rounded-full bg-on-ink shadow-thumb transition-[transform,width] duration-base ease-spring group-active/switch:not-data-[disabled]:w-4.5 data-[checked]:translate-x-4 data-[checked]:group-active/switch:not-data-[disabled]:translate-x-3.5 dark:bg-ink dark:data-[checked]:bg-on-ink" />
    </BaseSwitch.Root>
  );

  if (!label) return track;

  return (
    <label
      data-disabled={resolvedDisabled ? "" : undefined}
      className={cn(
        "inline-flex items-start justify-between gap-3 select-none data-[disabled]:opacity-45",
        resolvedDisabled ? "cursor-not-allowed" : "cursor-pointer",
        className,
      )}
    >
      <span className="flex min-w-0 flex-col gap-0.5">
        <span className="text-base text-text">{label}</span>
        {description ? <span className="text-sm text-secondary">{description}</span> : null}
      </span>
      <span className="mt-0.5 shrink-0">{track}</span>
    </label>
  );
}
