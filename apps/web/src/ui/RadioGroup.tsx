import { Radio as BaseRadio } from "@base-ui/react/radio";
import { RadioGroup as BaseRadioGroup } from "@base-ui/react/radio-group";
import type { ReactNode } from "react";

import { cn } from "./cn";
import { mergeDescribedBy, useFieldContext } from "./Field";
import { installFocusModalityTracker } from "./focusModality";

installFocusModalityTracker();

export interface RadioGroupProps<T extends string = string> {
  value?: T;
  defaultValue?: T;
  onValueChange?: (value: T) => void;
  disabled?: boolean;
  required?: boolean;
  readOnly?: boolean;
  name?: string;
  orientation?: "vertical" | "horizontal";
  "aria-label"?: string;
  "aria-labelledby"?: string;
  "aria-describedby"?: string;
  className?: string;
  children: ReactNode;
}

/**
 * Radio group built on Base UI RadioGroup and Radio. Arrow keys move selection
 * across items; wrap each choice in <RadioItem>.
 */
export function RadioGroup<T extends string = string>({
  value,
  defaultValue,
  onValueChange,
  disabled,
  required,
  readOnly,
  name,
  orientation = "vertical",
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  "aria-describedby": ariaDescribedBy,
  className,
  children,
}: RadioGroupProps<T>) {
  const field = useFieldContext();
  return (
    <BaseRadioGroup
      value={value}
      defaultValue={defaultValue}
      onValueChange={onValueChange ? (next) => onValueChange(next as T) : undefined}
      disabled={disabled ?? field?.disabled}
      required={required ?? field?.required}
      readOnly={readOnly}
      name={name}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      aria-describedby={mergeDescribedBy(field?.describedBy, ariaDescribedBy)}
      className={cn(orientation === "horizontal" ? "flex flex-wrap items-center gap-4" : "flex flex-col gap-2", className)}
    >
      {children}
    </BaseRadioGroup>
  );
}

export interface RadioItemProps {
  value: string;
  label: ReactNode;
  description?: ReactNode;
  disabled?: boolean;
  className?: string;
}

/** One option inside a <RadioGroup>. Clicking the label selects the option. */
export function RadioItem({ value, label, description, disabled = false, className }: RadioItemProps) {
  return (
    <label
      data-disabled={disabled ? "" : undefined}
      className={cn(
        "inline-flex items-start gap-2 select-none data-[disabled]:opacity-45",
        disabled ? "cursor-not-allowed" : "cursor-pointer",
        className,
      )}
    >
      <BaseRadio.Root
        value={value}
        disabled={disabled}
        className="press relative mt-0.5 inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-full border border-border-strong bg-surface-raised outline-none hover:border-text/40 focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg data-[checked]:border-ink data-[checked]:bg-ink data-[disabled]:cursor-not-allowed data-[disabled]:opacity-45 pointer-coarse:before:absolute pointer-coarse:before:-inset-3.5"
      >
        <BaseRadio.Indicator className="size-1.5 rounded-full bg-on-ink" />
      </BaseRadio.Root>
      <span className="flex min-w-0 flex-col gap-0.5">
        <span className="text-base text-text">{label}</span>
        {description ? <span className="text-sm text-secondary">{description}</span> : null}
      </span>
    </label>
  );
}
