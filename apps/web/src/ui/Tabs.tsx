import { Tabs as Base } from "@base-ui/react/tabs";
import { cva } from "class-variance-authority";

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

const indicator = cva(
  "absolute top-0.5 left-[var(--active-tab-left)] h-[var(--active-tab-height)] w-[var(--active-tab-width)] transition-[left,width] duration-base ease-standard",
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

/**
 * A segmented switch between views of one thing (「对话 / 队伍 3」). Default
 * `segmented` places an elevated thumb inside a subtle neutral track; `pills`
 * offers quiet borderless pill tabs.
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
  return (
    <Base.Root value={value} onValueChange={(next) => onChange(next as T)} className={stretch ? "flex w-full" : "inline-flex max-w-full"}>
      <div className={scroller({ stretch })}>
        <Base.List aria-label={label} className={list({ stretch, variant })}>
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
          <Base.Indicator className={indicator({ variant })} />
        </Base.List>
      </div>
    </Base.Root>
  );
}
