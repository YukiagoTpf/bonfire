import { cva } from "class-variance-authority";
import type { ReactNode } from "react";

import { StatusMark, type StatusMarkState } from "./agent/StatusMark";

/** The states of a session (ui-guidelines 4.3, 11.8). */
export type StateTone = "waiting" | "working" | "new" | "idle" | "offline";

const TONE_TO_STATUS: Record<Exclude<StateTone, "idle">, StatusMarkState> = {
  waiting: "needs",
  working: "working",
  new: "unread",
  offline: "offline",
};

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

/** A status mark delegating to `StatusMark` (design-system 4.2). Never alone: a word says the state too (4.3). */
export function StatusDot({ tone }: { tone: StateTone }) {
  if (tone === "idle") {
    return <span aria-hidden className="inline-block size-2 shrink-0 rounded-full bg-idle" />;
  }
  return <StatusMark state={TONE_TO_STATUS[tone]} slot={false} />;
}

/** Mark and word: 「○ 要你回答」「● 工作中」. */
export function StateLabel({ tone, children }: { tone: StateTone; children: ReactNode }) {
  return (
    <span className={text({ tone })}>
      <StatusDot tone={tone} />
      <span className="truncate">{children}</span>
    </span>
  );
}
