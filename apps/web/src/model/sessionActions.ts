import { hasHeadlessMoveOffer } from "./headlessMove";
import type { HubSnapshot, SessionView } from "./types";
import { canDeleteKeptWorktree } from "./worktree";

export function sessionActions(hub: HubSnapshot["hub"], session: SessionView) {
  const write = hub.role === "owner" || hub.role === "limited";
  return {
    rename: write && hub.caps.titles === true,
    organize: write && hub.caps.briefs === true && session.role !== "worker",
    compact: write && session.caps.compact && !session.ended,
    compactBusy: (session.working ?? session.attention === "working") || session.compacting === true,
    moveToHeadless: hasHeadlessMoveOffer(hub, session),
    deleteWorktree: canDeleteKeptWorktree({ hub }, session),
  };
}

/** Mirrors the Hub's cleanTitle (protocol §5.5). */
export function cleanSessionTitle(title: string): string {
  return title.replace(/\p{Cc}/gu, " ").trim();
}
