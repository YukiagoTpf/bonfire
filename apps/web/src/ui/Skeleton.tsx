import { cva } from "class-variance-authority";

import { cn } from "./cn";

const shape = cva("rounded-md bg-surface-sunken", {
  variants: {
    kind: {
      title: "h-4 w-2/5",
      line: "h-3 w-4/5",
      short: "h-3 w-1/3",
      avatar: "size-9 shrink-0 rounded-lg",
    },
  },
});

/**
 * Generic static placeholder block (ui-guidelines 5.3, 9.1). Pass width and
 * height via `className` (layout utilities only).
 */
export function Skeleton({ className }: { className?: string }) {
  return <span aria-hidden className={cn("block rounded-md bg-surface-sunken", className)} />;
}

/**
 * Holds the place of a row while there is no cache yet, so the page does
 * not jump when content comes (ui-guidelines 5.2, 5.3). Static: no
 * shimmer (9.1).
 */
export function SkeletonRow() {
  return (
    <div aria-hidden className="flex items-center gap-3 px-4 py-3">
      <span className={shape({ kind: "avatar" })} />
      <span className="flex flex-1 flex-col gap-2">
        <span className={shape({ kind: "title" })} />
        <span className={shape({ kind: "line" })} />
      </span>
    </div>
  );
}

export function SkeletonText({ lines = 3 }: { lines?: number }) {
  return (
    <div aria-hidden className="flex flex-col gap-2">
      {Array.from({ length: lines }, (_, i) => (
        <span key={`line-${i}`} className={shape({ kind: i === lines - 1 ? "short" : "line" })} />
      ))}
    </div>
  );
}
