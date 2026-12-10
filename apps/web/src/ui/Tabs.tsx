import { Tabs as Base } from "@base-ui/react/tabs";
import { cva } from "class-variance-authority";
import { useCallback, useLayoutEffect, useRef, useState } from "react";

import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";

installFocusModalityTracker();

// Tab is h-ctl-xs inside a p-0.5 list so the outer control is ctl-sm tall on both
// fine (24 + 4 = 28) and coarse (32 + 4 = 36) pointers; coarse expands the touch
// hit area invisibly to 44 px (32 + 6 + 6) without clipping inside the scroll box.
const tab = cva(
  "relative z-10 inline-flex h-ctl-xs cursor-pointer items-center justify-center gap-1.5 px-3 text-sm whitespace-nowrap text-secondary outline-none transition-colors duration-fast select-none hover:text-text data-[selected]:font-medium data-[selected]:text-text focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45 pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1.5",
  {
    variants: {
      stretch: { true: "min-w-0 flex-1", false: "flex-none" },
      variant: { segmented: "rounded-sm", pills: "rounded-full" },
    },
    defaultVariants: { stretch: false, variant: "segmented" },
  },
);

const scroller = cva("max-w-full overflow-x-auto overflow-y-hidden pointer-coarse:-my-1 pointer-coarse:py-1", {
  variants: { stretch: { true: "flex w-full", false: "inline-flex" } },
  defaultVariants: { stretch: false },
});

const list = cva("relative inline-flex items-center gap-0.5 p-0.5", {
  variants: {
    stretch: { true: "flex w-full", false: "" },
    variant: {
      segmented: "rounded-md bg-control",
      pills: "gap-1 rounded-full",
    },
  },
  defaultVariants: { stretch: false, variant: "segmented" },
});

// GPU-composited indicator (design-system 5.2): animates transform (translateX + scaleX) only,
// never left or width. Base width is 100 px (w-25), scaled cleanly to the active tab's width.
const indicator = cva(
  "pointer-events-none absolute top-0.5 left-0 h-ctl-xs w-25 origin-left data-[ready]:transition-transform duration-base ease-snappy",
  {
    variants: {
      variant: {
        segmented: "rounded-sm bg-surface-raised shadow-thumb",
        pills: "rounded-full bg-selected",
      },
    },
    defaultVariants: { variant: "segmented" },
  },
);

interface TabRect {
  left: number;
  width: number;
}

/**
 * A segmented switch between views of one thing (「对话 / 队伍 3」). Default
 * `segmented` places an elevated thumb inside a subtle neutral track; `pills`
 * offers quiet borderless pill tabs. Indicator glides via GPU transform only.
 */
export function Tabs<T extends string>({
  value,
  onChange,
  items,
  label,
  stretch = false,
  variant = "segmented",
}: {
  value: T;
  onChange: (value: T) => void;
  items: ReadonlyArray<{ value: T; label: string; count?: number }>;
  /** What is being switched, for screen readers. */
  label: string;
  stretch?: boolean;
  variant?: "segmented" | "pills";
}) {
  const listRef = useRef<HTMLDivElement>(null);
  const readyRef = useRef(false);
  const [rect, setRect] = useState<TabRect | null>(null);
  const [animate, setAnimate] = useState(false);

  const measure = useCallback(() => {
    const container = listRef.current;
    if (!container) return;
    const active = container.querySelector<HTMLElement>('[aria-selected="true"], [data-selected]');
    if (!active || active.offsetWidth <= 0) {
      setRect(null);
      return;
    }
    const next: TabRect = { left: active.offsetLeft, width: active.offsetWidth };
    setRect((cur) => (cur && cur.left === next.left && cur.width === next.width ? cur : next));
    if (!readyRef.current) {
      readyRef.current = true;
      requestAnimationFrame(() => setAnimate(true));
    }
  }, []);

  const layoutKey = `${value}:${items.length}:${stretch ? 1 : 0}`;
  useLayoutEffect(() => {
    if (layoutKey) measure();
  }, [layoutKey, measure]);

  useLayoutEffect(() => {
    const container = listRef.current;
    if (!container || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(container);
    return () => observer.disconnect();
  }, [measure]);

  return (
    <Base.Root value={value} onValueChange={(next) => onChange(next as T)} className={stretch ? "flex w-full" : "inline-flex max-w-full"}>
      <div className={scroller({ stretch })}>
        <Base.List ref={listRef} aria-label={label} className={list({ stretch, variant })}>
          {items.map((item) => (
            <Base.Tab key={item.value} value={item.value} className={tab({ stretch, variant })}>
              <span className="truncate">{item.label}</span>
              {item.count !== undefined ? (
                <span className="text-2xs leading-none font-normal text-tertiary tabular-nums">
                  {item.count}
                </span>
              ) : null}
            </Base.Tab>
          ))}
          <span
            aria-hidden
            data-tab-indicator=""
            data-ready={animate ? "" : undefined}
            className={cn(indicator({ variant }), !rect && "opacity-0")}
            style={rect ? { transform: `translateX(${rect.left}px) scaleX(${rect.width / 100})` } : undefined}
          />
        </Base.List>
      </div>
    </Base.Root>
  );
}
