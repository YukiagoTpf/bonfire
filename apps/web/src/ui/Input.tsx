import { Input as BaseInput } from "@base-ui/react/input";
import { cva, type VariantProps } from "class-variance-authority";
import type { ComponentPropsWithoutRef, ReactNode, Ref } from "react";

import { cn } from "./cn";
import { mergeDescribedBy, useFieldContext } from "./Field";

const inputFrame = cva(
  "w-full rounded-md border border-border bg-surface text-text transition-colors duration-fast ease-out hover:border-border-strong",
  {
    variants: {
      size: {
        sm: "h-ctl-sm text-sm",
        md: "h-ctl-md text-base",
      },
      mono: {
        true: "font-mono",
        false: "",
      },
    },
    defaultVariants: { size: "md", mono: false },
  },
);

const standaloneState =
  "px-3 placeholder:text-tertiary outline-none focus:border-focus/60 focus:ring-3 focus:ring-focus/15 focus-visible:outline-none aria-[invalid=true]:border-danger/60 aria-[invalid=true]:ring-danger/15 disabled:cursor-not-allowed disabled:opacity-50";

const wrappedState =
  "flex items-center gap-2 px-3 focus-within:border-focus/60 focus-within:ring-3 focus-within:ring-focus/15 has-[input[aria-invalid=true]]:border-danger/60 has-[input[aria-invalid=true]]:ring-danger/15 has-[input:disabled]:cursor-not-allowed has-[input:disabled]:opacity-50";

export type InputProps = Omit<ComponentPropsWithoutRef<"input">, "size"> &
  VariantProps<typeof inputFrame> & {
    /** Optional leading icon or glyph (rendered at size-4 in text-tertiary). */
    leading?: ReactNode;
    /** Optional trailing control (e.g. an IconButton). */
    trailing?: ReactNode;
    ref?: Ref<HTMLInputElement>;
  };

/**
 * Single-line text input built on Base UI Input. Automatically picks up
 * id, aria-describedby, aria-invalid, disabled and required from an enclosing
 * <Field>.
 */
export function Input({
  size,
  mono,
  leading,
  trailing,
  className,
  id,
  disabled,
  required,
  "aria-invalid": ariaInvalid,
  "aria-describedby": ariaDescribedBy,
  ref,
  ...props
}: InputProps) {
  const field = useFieldContext();
  const resolvedId = id ?? field?.id;
  const resolvedDisabled = disabled ?? field?.disabled;
  const resolvedRequired = required ?? field?.required;
  const resolvedInvalid = ariaInvalid ?? (field?.invalid ? true : undefined);
  const resolvedDescribedBy = mergeDescribedBy(field?.describedBy, ariaDescribedBy);

  const inputRender = resolvedId ? <input id={resolvedId} /> : undefined;

  if (!leading && !trailing) {
    return (
      <BaseInput
        ref={ref}
        id={resolvedId}
        render={inputRender}
        disabled={resolvedDisabled}
        required={resolvedRequired}
        aria-invalid={resolvedInvalid}
        aria-describedby={resolvedDescribedBy}
        className={cn(inputFrame({ size, mono }), standaloneState, className)}
        {...props}
      />
    );
  }

  return (
    <div className={cn(inputFrame({ size, mono }), wrappedState, className)}>
      {leading ? (
        <span aria-hidden className="flex shrink-0 items-center text-tertiary [&_svg]:size-4">
          {leading}
        </span>
      ) : null}
      <BaseInput
        ref={ref}
        id={resolvedId}
        render={inputRender}
        disabled={resolvedDisabled}
        required={resolvedRequired}
        aria-invalid={resolvedInvalid}
        aria-describedby={resolvedDescribedBy}
        className="h-full min-w-0 flex-1 bg-transparent text-inherit placeholder:text-tertiary outline-none focus-visible:outline-none disabled:cursor-not-allowed"
        {...props}
      />
      {trailing ? <span className="-mr-1.5 flex shrink-0 items-center">{trailing}</span> : null}
    </div>
  );
}
