import type { SessionView as Session } from "@/model/types";

import { useAsks, type Ask } from "../layoutH/useAsks";

/** What a row asks in layout I: layout H's ask (with the Worker it comes from when a Leader passes one up). */
export type IAsk = Ask;

export interface IAskControls {
  askOf: (s: Session) => IAsk | undefined;
  held: (id: string) => boolean;
  answered: (id: string) => boolean;
  expanded: string | null;
  toggle: (id: string) => void;
  collapse: () => void;
}

/**
 * Answers in place on layout I's rows: layout H's useAsks, the same rule
 * for who asks (askTarget), with I's word for a permission that only
 * opens (「进去看」, 6.4). Nothing is read out here: the Leader table is not
 * the only place on screen that shows the question. A question asked in
 * words is answered in its session's tab, under the question pinned
 * above the input (PinnedAsk), not on the row too: one draft, one place.
 */
export function useIAsks(): IAskControls {
  return useAsks({ announce: false, openLabel: "进去看", replyInPlace: false });
}
