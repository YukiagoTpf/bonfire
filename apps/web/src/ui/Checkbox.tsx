import { Checkbox as BaseCheckbox } from "@base-ui/react/checkbox";
import { useId, type ReactNode } from "react";

import { cn } from "./cn";
import { mergeDescribedBy, useFieldContext } from "./Field";
import { installFocusModalityTracker } from "./focusModality";
import { DoneIcon } from "./icons";

installFocusModalityTracker();

export interface CheckboxProps {
  checked?: boolean;
  defaultChecked?: boolean;
  onCheckedChange?: (checked: boolean) => void;
  indeterminate?: boolean;
  disabled?: boolean;
  required?: boolean;
  readOnly?: boolean;
  name?: string;
  value?: string;
  id?: string;
  /** Visible label next to the box; clicking it toggles the checkbox. */
  label?: ReactNode;
  /** Optional secondary line under the label. */
  description?: ReactNode;
  "aria-label"?: string;
  "aria-describedby"?: string;
  className?: string;
}

/**
 * Checkbox built on Base UI Checkbox. Supports checked, unchecked and
 * indeterminate states, label-click toggling, press feedback, and a 44 px
 * coarse-pointer hit area.
 */
export function Checkbox({
  checked,
  defaultChecked,
  onCheckedChange,
  indeterminate = false,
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
}: CheckboxProps) {
  const field = useFieldContext();
  const generatedId = useId();
  const controlId = id ?? (label ? generatedId : field?.id);
  const labelId = label ? `${controlId}-label` : undefined;
  const resolvedDisabled = disabled ?? field?.disabled ?? false;
  const resolvedRequired = required ?? field?.required ?? false;
  const resolvedDescribedBy = mergeDescribedBy(field?.describedBy, ariaDescribedBy);

  const box = (
    <BaseCheckbox.Root
      id={controlId}
      nativeButton
      render={<button type="button" aria-label={ariaLabel} aria-labelledby={labelId} />}
      name={name}
      value={value}
      checked={checked}
      defaultChecked={defaultChecked}
      onCheckedChange={onCheckedChange ? (next) => onCheckedChange(next) : undefined}
      indeterminate={indeterminate}
      disabled={resolvedDisabled}
      required={resolvedRequired}
      readOnly={readOnly}
      aria-label={ariaLabel}
      aria-labelledby={labelId}
      aria-describedby={resolvedDescribedBy}
      className={cn(
        "press relative inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-xs border border-border-strong bg-surface-raised text-on-ink outline-none hover:border-text/40 focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg data-[checked]:border-ink data-[checked]:bg-ink data-[indeterminate]:border-ink data-[indeterminate]:bg-ink data-[disabled]:cursor-not-allowed data-[disabled]:opacity-45 pointer-coarse:before:absolute pointer-coarse:before:-inset-3.5",
        label ? "mt-0.5" : className,
      )}
    >
      <BaseCheckbox.Indicator className="flex items-center justify-center text-on-ink">
        {indeterminate ? <span aria-hidden className="h-0.5 w-2 rounded-full bg-current" /> : <DoneIcon aria-hidden className="size-3" />}
      </BaseCheckbox.Indicator>
    </BaseCheckbox.Root>
  );

  if (!label) return box;

  return (
    <div
      data-disabled={resolvedDisabled ? "" : undefined}
      className={cn(
        "inline-flex items-start gap-2 select-none data-[disabled]:opacity-45",
        resolvedDisabled && "cursor-not-allowed",
        className,
      )}
    >
      {box}
      <label
        id={labelId}
        htmlFor={controlId}
        className={cn("flex min-w-0 flex-col gap-0.5", resolvedDisabled ? "cursor-not-allowed" : "cursor-pointer")}
      >
        <span className="text-base text-text">{label}</span>
        {description ? <span className="text-sm text-secondary">{description}</span> : null}
      </label>
    </div>
  );
}
