import { cva, type VariantProps } from "class-variance-authority";
import { useCallback, useLayoutEffect, useRef, type ChangeEvent, type ComponentPropsWithoutRef, type Ref } from "react";

import { cn } from "./cn";
import { mergeDescribedBy, useFieldContext } from "./Field";

const textareaStyles = cva(
  "block min-h-20 w-full resize-none rounded-md border-hairline px-3 py-2 text-base pointer-coarse:text-md text-text placeholder:text-placeholder transition-[border-color,box-shadow,background-color] duration-fast ease-out outline-none focus:border-focus/55 focus:ring-2 focus:ring-focus/25 focus-visible:outline-none aria-[invalid=true]:border-danger/60 aria-[invalid=true]:ring-2 aria-[invalid=true]:ring-danger/20 disabled:cursor-not-allowed disabled:text-disabled",
  {
    variants: {
      variant: {
        outline: "border-border-input bg-surface shadow-xs hover:border-border-strong",
        filled: "border-transparent bg-surface-sunken hover:bg-hover focus:bg-surface",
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
    defaultVariants: { variant: "outline", mono: false, previewState: "rest" },
  },
);

/** Computes the clamped pixel height for an auto-growing textarea. */
export function computeTextareaHeight({
  scrollHeight,
  lineHeight,
  verticalPadding,
  verticalBorder,
  maxRows,
}: {
  scrollHeight: number;
  lineHeight: number;
  verticalPadding: number;
  verticalBorder: number;
  maxRows?: number;
}): { height: number; overflow: boolean } {
  const contentHeight = scrollHeight + verticalBorder;
  if (!maxRows || maxRows <= 0 || lineHeight <= 0) {
    return { height: contentHeight, overflow: false };
  }
  const maxHeight = Math.ceil(lineHeight * maxRows + verticalPadding + verticalBorder);
  if (contentHeight > maxHeight) {
    return { height: maxHeight, overflow: true };
  }
  return { height: contentHeight, overflow: false };
}

export type TextareaProps = ComponentPropsWithoutRef<"textarea"> &
  VariantProps<typeof textareaStyles> & {
    /** Grow height automatically with content instead of showing scrollbars immediately. */
    autoGrow?: boolean;
    /** Cap auto-grow height at this many lines; scrolls beyond that. */
    maxRows?: number;
    ref?: Ref<HTMLTextAreaElement>;
  };

/**
 * Multi-line text input matching Input's chrome, with optional auto-grow
 * bounded by maxRows. Picks up ids and aria state from an enclosing <Field>.
 */
export function Textarea({
  variant,
  mono,
  previewState,
  autoGrow = false,
  maxRows,
  className,
  id,
  disabled,
  required,
  value,
  defaultValue,
  onChange,
  "aria-invalid": ariaInvalid,
  "aria-describedby": ariaDescribedBy,
  ref,
  ...props
}: TextareaProps) {
  const field = useFieldContext();
  const innerRef = useRef<HTMLTextAreaElement | null>(null);

  const assignRef = useCallback(
    (node: HTMLTextAreaElement | null) => {
      innerRef.current = node;
      if (typeof ref === "function") ref(node);
      else if (ref) ref.current = node;
    },
    [ref],
  );

  const syncHeight = useCallback(
    (_controlled?: TextareaProps["value"]) => {
      const el = innerRef.current;
      if (!el || !autoGrow) return;
      // Measure at collapsed height inside layout phase so there is no visible jump.
      el.style.height = "auto";
      const style = window.getComputedStyle(el);
      const lineHeight = Number.parseFloat(style.lineHeight) || Number.parseFloat(style.fontSize) * 1.5 || 22;
      const verticalPadding = (Number.parseFloat(style.paddingTop) || 0) + (Number.parseFloat(style.paddingBottom) || 0);
      const verticalBorder = (Number.parseFloat(style.borderTopWidth) || 0) + (Number.parseFloat(style.borderBottomWidth) || 0);
      const { height, overflow } = computeTextareaHeight({
        scrollHeight: el.scrollHeight,
        lineHeight,
        verticalPadding,
        verticalBorder,
        maxRows,
      });
      el.style.height = `${height}px`;
      el.style.overflowY = overflow ? "auto" : "hidden";
    },
    [autoGrow, maxRows],
  );

  useLayoutEffect(() => {
    if (!autoGrow) return;
    syncHeight(value);
  }, [autoGrow, value, syncHeight]);

  const handleChange = (event: ChangeEvent<HTMLTextAreaElement>) => {
    onChange?.(event);
    if (autoGrow) syncHeight();
  };

  return (
    <textarea
      ref={assignRef}
      id={id ?? field?.id}
      disabled={disabled ?? field?.disabled}
      required={required ?? field?.required}
      aria-invalid={ariaInvalid ?? (field?.invalid ? true : undefined)}
      aria-describedby={mergeDescribedBy(field?.describedBy, ariaDescribedBy)}
      value={value}
      defaultValue={defaultValue}
      onChange={handleChange}
      className={cn(textareaStyles({ variant, mono, previewState }), className)}
      {...props}
    />
  );
}
