import { Tabs as Base } from "@base-ui/react/tabs";
import { cva } from "class-variance-authority";

// Stretched: equal parts that may cut their labels short; otherwise each
// tab is as wide as its label.
const tab = cva(
  "relative z-10 inline-flex h-7 cursor-pointer items-center justify-center gap-1 rounded-md px-3 text-xs whitespace-nowrap text-secondary outline-none data-[selected]:text-text pointer-coarse:h-9",
  { variants: { stretch: { true: "min-w-0 flex-1", false: "flex-none" } }, defaultVariants: { stretch: false } },
);

const list = cva("relative inline-flex max-w-full items-center gap-0.5 overflow-x-auto rounded-lg bg-surface-sunken p-0.5", {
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
    <Base.Root value={value} onValueChange={(next) => onChange(next as T)}>
      <Base.List aria-label={label} className={list({ stretch })}>
        {items.map((item) => (
          <Base.Tab
            key={item.value}
            value={item.value}
            className={tab({ stretch })}
          >
            <span className="truncate">{item.label}</span>
            {item.count !== undefined ? <span className="text-tertiary">{item.count}</span> : null}
          </Base.Tab>
        ))}
        <Base.Indicator className="absolute top-0.5 left-[var(--active-tab-left)] h-[var(--active-tab-height)] w-[var(--active-tab-width)] rounded-md bg-surface shadow-sm transition-[left,width] duration-base ease-standard" />
      </Base.List>
    </Base.Root>
  );
}
