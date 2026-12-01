import { Tabs as Base } from "@base-ui/react/tabs";
import { cva } from "class-variance-authority";

// Tab is h-ctl-xs inside a p-0.5 list so the outer control is ctl-sm tall on both
// fine (24 + 4 = 28) and coarse (32 + 4 = 36) pointers; coarse expands the touch
// hit area invisibly to 44 px (32 + 6 + 6) without clipping inside the scroll box.
const tab = cva(
  "relative z-10 inline-flex h-ctl-xs cursor-pointer items-center justify-center gap-1.5 rounded-md px-3 text-sm whitespace-nowrap text-secondary outline-none transition-colors duration-fast select-none hover:text-text data-[selected]:text-text focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1.5",
  { variants: { stretch: { true: "min-w-0 flex-1", false: "flex-none" } }, defaultVariants: { stretch: false } },
);

const scroller = cva("max-w-full overflow-x-auto pointer-coarse:-my-1 pointer-coarse:py-1", {
  variants: { stretch: { true: "flex w-full", false: "inline-flex" } },
  defaultVariants: { stretch: false },
});

const list = cva("relative inline-flex items-center gap-0.5 rounded-lg bg-surface-sunken p-0.5", {
  variants: { stretch: { true: "flex w-full", false: "" } },
  defaultVariants: { stretch: false },
});

/**
 * A segmented switch between views of one thing (「对话 / 队伍 3」). The
 * page shows the chosen view itself.
 */
export function Tabs<T extends string>({
  value,
  onChange,
  items,
  label,
  stretch = false,
}: {
  value: T;
  onChange: (value: T) => void;
  items: ReadonlyArray<{ value: T; label: string; count?: number }>;
  /** What is being switched, for screen readers. */
  label: string;
  stretch?: boolean;
}) {
  return (
    <Base.Root value={value} onValueChange={(next) => onChange(next as T)} className={stretch ? "flex w-full" : "inline-flex max-w-full"}>
      <div className={scroller({ stretch })}>
        <Base.List aria-label={label} className={list({ stretch })}>
          {items.map((item) => (
            <Base.Tab key={item.value} value={item.value} className={tab({ stretch })}>
              <span className="truncate">{item.label}</span>
              {item.count !== undefined ? (
                <span className="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-hover px-1 text-2xs leading-none font-medium text-secondary tabular-nums">
                  {item.count}
                </span>
              ) : null}
            </Base.Tab>
          ))}
          <Base.Indicator className="absolute top-0.5 left-[var(--active-tab-left)] h-[var(--active-tab-height)] w-[var(--active-tab-width)] rounded-md bg-surface shadow-thumb transition-[left,width] duration-slow ease-spring dark:bg-surface-raised" />
        </Base.List>
      </div>
    </Base.Root>
  );
}
