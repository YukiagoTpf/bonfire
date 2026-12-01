import { Field as BaseField } from "@base-ui/react/field";
import { createContext, useContext, useId, type ReactNode } from "react";

import { cn } from "./cn";
import { AlertIcon } from "./icons";

export interface FieldContextValue {
  id: string;
  descriptionId?: string;
  errorId?: string;
  describedBy?: string;
  invalid: boolean;
  disabled: boolean;
  required: boolean;
}

const FieldContext = createContext<FieldContextValue | null>(null);

/** Reads the enclosing <Field>'s ids and aria state (null when used standalone). */
export function useFieldContext(): FieldContextValue | null {
  return useContext(FieldContext);
}

/** Merges a field's aria-describedby with any caller-supplied value. */
export function mergeDescribedBy(...parts: Array<string | undefined>): string | undefined {
  const joined = parts
    .flatMap((part) => (part ? part.trim().split(/\s+/u) : []))
    .filter(Boolean);
  return joined.length > 0 ? Array.from(new Set(joined)).join(" ") : undefined;
}

export interface FieldProps {
  /** Visible field label. */
  label?: ReactNode;
  /** Short helper text below the control. */
  description?: ReactNode;
  /** Validation error message; marks the control invalid and shows an alert icon. */
  error?: ReactNode;
  /** Explicit id for the control; defaults to a stable useId(). */
  id?: string;
  /** Form field name passed to Base UI Field.Root. */
  name?: string;
  disabled?: boolean;
  invalid?: boolean;
  required?: boolean;
  className?: string;
  children: ReactNode;
}

/**
 * Form field wrapper: pairs a label, control, optional description and error
 * message, wiring htmlFor, aria-describedby and aria-invalid automatically.
 */
export function Field({
  label,
  description,
  error,
  id,
  name,
  disabled = false,
  invalid = false,
  required = false,
  className,
  children,
}: FieldProps) {
  const generatedId = useId();
  const controlId = id ?? generatedId;
  const hasDescription = description !== undefined && description !== null && description !== false && description !== "";
  const hasError = error !== undefined && error !== null && error !== false && error !== "";
  const isInvalid = invalid || hasError;
  const descriptionId = hasDescription ? `${controlId}-description` : undefined;
  const errorId = hasError ? `${controlId}-error` : undefined;
  const describedBy = mergeDescribedBy(descriptionId, errorId);

  return (
    <FieldContext.Provider
      value={{
        id: controlId,
        descriptionId,
        errorId,
        describedBy,
        invalid: isInvalid,
        disabled,
        required,
      }}
    >
      <BaseField.Root name={name} disabled={disabled} invalid={isInvalid} className={cn("flex flex-col gap-1.5", className)}>
        {label !== undefined && label !== null && label !== false ? (
          <BaseField.Label htmlFor={controlId} className="inline-flex items-center gap-1 text-sm font-medium text-text data-[disabled]:opacity-45">
            <span>{label}</span>
            {required ? (
              <span aria-hidden className="text-danger">
                *
              </span>
            ) : null}
          </BaseField.Label>
        ) : null}
        {children}
        {hasDescription ? (
          <BaseField.Description id={descriptionId} className="text-sm text-secondary">
            {description}
          </BaseField.Description>
        ) : null}
        {hasError ? (
          <BaseField.Error id={errorId} match role="alert" className="flex items-start gap-1 text-xs text-danger">
            <AlertIcon aria-hidden className="mt-0.5 size-3.5 shrink-0" />
            <span className="min-w-0 flex-1">{error}</span>
          </BaseField.Error>
        ) : null}
      </BaseField.Root>
    </FieldContext.Provider>
  );
}
