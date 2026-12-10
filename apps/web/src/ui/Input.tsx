import { Input as BaseInput } from "@base-ui/react/input";
import { cva, type VariantProps } from "class-variance-authority";
import type { ComponentPropsWithoutRef, ReactNode, Ref } from "react";

import { cn } from "./cn";
import { mergeDescribedBy, useFieldContext } from "./Field";

const inputFrame = cva(
  "w-full rounded-md border-hairline text-text transition-[border-color,box-shadow,background-color] duration-fast ease-out",
  {
    variants: {
      size: {
        sm: "h-ctl-md pointer-coarse:h-12 text-sm pointer-coarse:text-md",
        md: "h-ctl-lg pointer-coarse:h-12 text-base pointer-coarse:text-md",
      },
      variant: {
        outline: "border-border-input bg-surface shadow-xs hover:border-border-strong",
        filled: "border-transparent bg-surface-sunken hover:bg-hover focus:bg-surface focus-within:bg-surface",
      },
      mono: {
        true: "font-mono",
        false: "",
      },
      previewState: {
        rest: "",
        hover: "border-border-strong",
        focus: "border-focus/55 ring-2 ring-focus/25",
      },
    },
    defaultVariants: { size: "md", variant: "outline", mono: false, previewState: "rest" },
  },
);

const standaloneState =
  "px-3 placeholder:text-placeholder outline-none focus:border-focus/55 focus:ring-2 focus:ring-focus/25 focus-visible:outline-none aria-[invalid=true]:border-danger/60 aria-[invalid=true]:ring-2 aria-[invalid=true]:ring-danger/20 disabled:cursor-not-allowed disabled:text-disabled";

const wrappedState =
  "flex items-center gap-2 px-3 focus-within:border-focus/55 focus-within:ring-2 focus-within:ring-focus/25 has-[input[aria-invalid=true]]:border-danger/60 has-[input[aria-invalid=true]]:ring-2 has-[input[aria-invalid=true]]:ring-danger/20 has-[input:disabled]:cursor-not-allowed has-[input:disabled]:text-disabled";

export type InputProps = Omit<ComponentPropsWithoutRef<"input">, "size"> &
  VariantProps<typeof inputFrame> & {
    /** Optional leading icon or glyph (rendered at size-4 in text-tertiary). */
    leading?: ReactNode;
    /** Optional trailing control (e.g. an IconButton). */
    trailing?: ReactNode;
    ref?: Ref<HTMLInputElement>;
  };

/**
 * Single-line text input built on Base UI Input. Default height is 36 px
 * (md) / 32 px (sm) on fine pointers with a soft 2 px focus ring. Picks up
 * id, aria-describedby, aria-invalid, disabled and required from <Field>.
 */
export function Input({
  size,
  variant,
  mono,
  previewState,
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
        className={cn(inputFrame({ size, variant, mono, previewState }), standaloneState, className)}
        {...props}
      />
    );
  }

  return (
    <div className={cn(inputFrame({ size, variant, mono, previewState }), wrappedState, className)}>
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
        className="h-full min-w-0 flex-1 bg-transparent text-inherit placeholder:text-placeholder outline-none focus-visible:outline-none disabled:cursor-not-allowed disabled:text-disabled"
        {...props}
      />
      {trailing ? <span className="-mr-1.5 flex shrink-0 items-center">{trailing}</span> : null}
    </div>
  );
}
