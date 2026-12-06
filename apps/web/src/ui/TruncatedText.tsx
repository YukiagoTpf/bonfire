import { cva } from "class-variance-authority";
import { useCallback, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";

import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";
import { Tooltip } from "./Tooltip";

installFocusModalityTracker();

const MAX_TWO_SEG_TAIL_CHARS = 28;

export type TruncatedTag = "span" | "p" | "code" | "h1" | "h2" | "h3" | "div";
export type TruncatedVariant = "text" | "path";
export type TruncatedTone = "inherit" | "text" | "secondary" | "tertiary";
export type TruncatedSize = "inherit" | "xs" | "sm" | "base" | "lg";
export type TruncatedWeight = "inherit" | "normal" | "medium";

const BLOCK_TAGS = new Set<TruncatedTag>(["p", "div", "h1", "h2", "h3"]);

const textStyle = cva("min-w-0 max-w-full rounded-xs outline-none focus-visible:ring-2 focus-visible:ring-focus/45", {
  variants: {
    tone: {
      inherit: "",
      text: "text-text",
      secondary: "text-secondary",
      tertiary: "text-tertiary",
    },
    size: {
      inherit: "",
      xs: "text-xs",
      sm: "text-sm",
      base: "text-base",
      lg: "text-lg",
    },
    weight: {
      inherit: "",
      normal: "font-normal",
      medium: "font-medium",
    },
    mono: {
      true: "font-mono",
      false: "",
    },
    selectable: {
      true: "select-text",
      false: "",
    },
  },
  defaultVariants: {
    tone: "inherit",
    size: "inherit",
    weight: "inherit",
    mono: false,
    selectable: false,
  },
});

function subscribeTouchOnly(listener: () => void): () => void {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return () => undefined;
  const hoverNone = window.matchMedia("(hover: none)");
  const anyHover = window.matchMedia("(any-hover: hover)");
  hoverNone?.addEventListener?.("change", listener);
  anyHover?.addEventListener?.("change", listener);
  return () => {
    hoverNone?.removeEventListener?.("change", listener);
    anyHover?.removeEventListener?.("change", listener);
  };
}

function getTouchOnly(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return Boolean(window.matchMedia("(hover: none)")?.matches) && !window.matchMedia("(any-hover: hover)")?.matches;
}

function useTouchOnly(): boolean {
  return useSyncExternalStore(subscribeTouchOnly, getTouchOnly, () => false);
}

function overflows(el: HTMLElement | null): boolean {
  return Boolean(el && el.scrollWidth > el.clientWidth);
}

/**
 * Splits a path or `machine · /path/to/dir` line into `[head, tail]` so CSS
 * truncates `head` in the middle while keeping the last 1–2 segments visible
 * and preserving `head + tail === text` for selection and copy.
 */
export function splitMiddlePath(text: string): [head: string, tail: string] {
  let end = text.length;
  while (end > 0 && (text[end - 1] === "/" || text[end - 1] === "\\")) {
    end--;
  }
  if (end === 0) return [text, ""];

  const splits: number[] = [];
  for (let i = 1; i < end; i++) {
    const ch = text[i];
    if (ch !== "/" && ch !== "\\") continue;
    const prev = text[i - 1];
    // Keep protocol/UNC double slashes and `machine · /root` separator intact.
    if (prev === "/" || prev === "\\" || prev === " ") continue;
    splits.push(i);
  }
  if (splits.length === 0) return [text, ""];

  let splitAt = splits[splits.length - 1]!;
  if (splits.length >= 3) {
    const twoSeg = splits[splits.length - 2]!;
    if (text.length - twoSeg <= MAX_TWO_SEG_TAIL_CHARS) {
      splitAt = twoSeg;
    }
  }
  return [text.slice(0, splitAt), text.slice(splitAt)];
}

export interface TruncatedTextProps {
  children: string;
  as?: TruncatedTag;
  variant?: TruncatedVariant;
  tone?: TruncatedTone;
  size?: TruncatedSize;
  weight?: TruncatedWeight;
  mono?: boolean;
  selectable?: boolean;
  /** Enables `tabIndex={0}` when truncated on hover-capable devices (disable inside buttons). */
  focusable?: boolean;
  /** Suppresses the internal Tooltip when an outer interactive parent hosts the Tooltip. */
  noTooltip?: boolean;
  /** Reports whether the rendered text currently overflows its box. */
  onTruncatedChange?: (truncated: boolean) => void;
  /** Layout classes only (e.g. `min-w-0 flex-1`, `w-full`). */
  className?: string;
}

/**
 * Single-line text that reveals its full value in `Tooltip` on hover and
 * keyboard focus when (and only when) actually truncated. Touch-only layouts
 * stay selectable without extra tab stops or focus rings (ui-guidelines 3.7).
 */
export function TruncatedText({
  children: text,
  as = "span",
  variant = "text",
  tone = "inherit",
  size = "inherit",
  weight = "inherit",
  mono,
  selectable,
  focusable = true,
  noTooltip = false,
  onTruncatedChange,
  className,
}: TruncatedTextProps) {
  const isPath = variant === "path";
  const resolvedMono = mono ?? isPath;
  const resolvedSelectable = selectable ?? isPath;
  const touchOnly = useTouchOnly();

  const rootRef = useRef<HTMLElement | null>(null);
  const setRootRef = useCallback((el: HTMLElement | null) => {
    rootRef.current = el;
  }, []);
  const headRef = useRef<HTMLSpanElement | null>(null);
  const tailRef = useRef<HTMLSpanElement | null>(null);
  const [truncated, setTruncated] = useState(false);

  const [head, tail] = isPath ? splitMiddlePath(text) : [text, ""];

  const onTruncatedChangeRef = useRef(onTruncatedChange);
  useLayoutEffect(() => {
    onTruncatedChangeRef.current = onTruncatedChange;
  });

  useLayoutEffect(() => {
    const measure = () => {
      const root = rootRef.current;
      if (!root || !text) {
        setTruncated(false);
        return;
      }
      const next = isPath ? overflows(root) || overflows(headRef.current) || overflows(tailRef.current) : overflows(root);
      setTruncated((prev) => (prev === next ? prev : next));
    };

    measure();
    const root = rootRef.current;
    if (!root || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(root);
    if (isPath && headRef.current) observer.observe(headRef.current);
    if (isPath && tailRef.current) observer.observe(tailRef.current);
    return () => observer.disconnect();
  }, [text, isPath]);

  useLayoutEffect(() => {
    onTruncatedChangeRef.current?.(truncated);
  }, [truncated]);

  const canFocus = truncated && focusable && !touchOnly;
  const block = BLOCK_TAGS.has(as);
  const layoutClass = isPath
    ? block
      ? "flex items-baseline"
      : "inline-flex items-baseline align-bottom"
    : block
      ? "block truncate"
      : "inline-block truncate align-bottom";

  const Tag = as;
  const node = (
    <Tag
      ref={setRootRef}
      data-truncated-text=""
      data-truncated={truncated ? "true" : undefined}
      // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- truncated identifier needs keyboard focus to reveal full text in Tooltip (ui-guidelines 3.7)
      tabIndex={canFocus ? 0 : undefined}
      aria-label={canFocus ? text : undefined}
      className={cn(
        layoutClass,
        textStyle({ tone, size, weight, mono: resolvedMono, selectable: resolvedSelectable }),
        className,
      )}
    >
      {isPath ? (
        <>
          <span ref={headRef} className="min-w-0 truncate">
            {head}
          </span>
          {tail ? (
            <span ref={tailRef} className="max-w-full shrink-0 truncate">
              {tail}
            </span>
          ) : null}
        </>
      ) : (
        text
      )}
    </Tag>
  );

  if (noTooltip) return node;
  return (
    <Tooltip label={text} variant={isPath ? "path" : "wrap"} disabled={!truncated}>
      {node}
    </Tooltip>
  );
}

/** Convenience alias for `TruncatedText` with `variant="path"`. */
export function TruncatedPath({ variant = "path", ...props }: TruncatedTextProps) {
  return <TruncatedText variant={variant} {...props} />;
}
