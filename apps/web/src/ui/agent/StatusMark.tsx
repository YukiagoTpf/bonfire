import type { HomeMark } from "@/model/home";
import type { Attention } from "@/model/types";

import { cn } from "../cn";
import { AlertIcon, DoneIcon } from "../icons";

/** Unified status vocabulary (design-system 4.2): every shape sits inside one 16×16 slot. */
export type StatusMarkState =
  | "needs"
  | "error"
  | "working"
  | "unread"
  | "done"
  | "online"
  | "offline"
  | "idle";

export const STATUS_MARK_LABEL: Record<StatusMarkState, string> = {
  needs: "需要你",
  error: "出错",
  working: "工作中",
  unread: "新进展",
  done: "已完成",
  online: "在线",
  offline: "离线",
  idle: "空闲",
};

export interface StatusMarkProps {
  state: StatusMarkState;
  /** Accessible label when `decorative` is false. Defaults to the canonical Chinese state word. */
  label?: string;
  /** Keep the fixed 16×16 slot so list row titles never shift on state changes (design-system 3.5). Default true. */
  slot?: boolean;
  /** Hide from screen readers when adjacent visible text already names the state. Default true. */
  decorative?: boolean;
  /** Animate entry with `motion-pop` on needs-you ring or done check (design-system 5.1). */
  pop?: boolean;
  /** Mark as a list row leading slot for layout alignment checks (design-system 3.5). */
  leading?: boolean;
}

/** Map a `HomeMark` from `model/home.ts` into a `StatusMarkState`. */
export function homeMarkToStatus(mark: HomeMark | "offline"): StatusMarkState {
  if (mark === "none") return "idle";
  return mark;
}

/** Map a session's `Attention` (plus optional error/ended flags) into a `StatusMarkState`. */
export function attentionToStatus(
  attention: Attention,
  opts?: { error?: boolean; ended?: boolean; offline?: boolean },
): StatusMarkState {
  if (opts?.error) return "error";
  if (opts?.offline) return "offline";
  if (attention === "waiting") return "needs";
  if (attention === "working") return "working";
  if (attention === "new") return "unread";
  if (opts?.ended) return "done";
  return "idle";
}

/**
 * Single 16×16 status slot (design-system 3.5, 4.2):
 * - `needs`: red hollow ring
 * - `error`: red danger triangle
 * - `working`: ember solid dot
 * - `unread` / `online`: ink solid dot
 * - `done`: ink check
 * - `offline`: muted hollow ring
 * - `idle`: empty reserved slot
 */
export function StatusMark({
  state,
  label,
  slot = true,
  decorative = true,
  pop = false,
  leading = false,
}: StatusMarkProps) {
  const ariaLabel = label ?? STATUS_MARK_LABEL[state];
  const popClass = pop ? "motion-pop" : undefined;

  let glyph = null;
  switch (state) {
    case "needs":
      glyph = (
        <span
          className={cn(
            "size-2.5 rounded-full border-2 border-needs",
            pop ? "motion-pop" : "motion-pop",
          )}
        />
      );
      break;
    case "error":
      glyph = <AlertIcon aria-hidden className={cn("size-3.5 text-danger", popClass)} />;
      break;
    case "working":
      glyph = <span className="size-2 rounded-full bg-ember" />;
      break;
    case "unread":
    case "online":
      glyph = <span className="size-2 rounded-full bg-ink" />;
      break;
    case "done":
      glyph = <DoneIcon aria-hidden className={cn("size-3.5 text-text", popClass)} />;
      break;
    case "offline":
      glyph = <span className="size-2 rounded-full border border-tertiary" />;
      break;
    case "idle":
      glyph = null;
      break;
  }

  return (
    <span
      data-status-mark={state}
      data-row-leading={leading ? "mark" : undefined}
      role={decorative ? undefined : "img"}
      aria-label={decorative ? undefined : ariaLabel}
      aria-hidden={decorative ? true : undefined}
      className={cn(
        "inline-grid shrink-0 place-items-center align-middle",
        slot ? "size-4" : "size-auto",
      )}
    >
      {glyph}
    </span>
  );
}
