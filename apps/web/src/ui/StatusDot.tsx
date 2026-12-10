import { cva } from "class-variance-authority";
import type { ReactNode } from "react";

/** The states of a session (ui-guidelines 4.3, 11.8). */
export type StateTone = "waiting" | "working" | "new" | "idle" | "offline";

const dot = cva("inline-block size-2 shrink-0 rounded-full", {
  variants: {
    tone: {
      waiting: "bg-waiting motion-pop",
      working: "bg-working",
      new: "bg-new",
      idle: "bg-idle",
      offline: "bg-offline",
    },
  },
});

const text = cva("inline-flex min-w-0 items-center gap-1.5 text-xs tabular-nums", {
  variants: {
    tone: {
      waiting: "text-waiting-text",
      working: "text-working-text",
      new: "text-new-text",
      idle: "text-idle-text",
      offline: "text-offline-text",
    },
  },
});

/** A coloured dot. Never alone: a word says the state too (4.3). */
export function StatusDot({ tone }: { tone: StateTone }) {
  return <span aria-hidden className={dot({ tone })} />;
}

/** Dot and word: 「● 要你回答」. */
export function StateLabel({ tone, children }: { tone: StateTone; children: ReactNode }) {
  return (
    <span className={text({ tone })}>
      <StatusDot tone={tone} />
      <span className="truncate">{children}</span>
    </span>
  );
}
