import { agoFor, stalledProgressText } from "./format";
import type { HubSnapshot, SessionView, TroubleView } from "./types";

/** Trouble attached to a session only when the hub announced `trouble` capability. */
export function activeTrouble(hub: Pick<HubSnapshot, "hub">, session: SessionView | undefined): TroubleView | undefined {
  if (!session?.trouble || !hub.hub.caps.trouble || session.attention === "archived" || session.paneUnverified) return undefined;
  return session.trouble;
}

/** Stalled and escalated to Leader/Keeper rather than waiting directly on the user. */
export function hasParentToldTrouble(hub: Pick<HubSnapshot, "hub">, session: SessionView | undefined): boolean {
  const trouble = activeTrouble(hub, session);
  return Boolean(trouble && trouble.kind === "stalled" && trouble.parentTold && !session?.ended);
}

/**
 * Stall or interruption waiting for the user's decision:
 * - `stalled`: requires `attention === "waiting"` and `!parentTold` (so Keeper step 1
 *   auto-nudge while still working stays out of user asks, while step >= 2 Workers
 *   and Leaders with `parentTold === false` surface).
 * - `interrupted`: requires `!parentTold`.
 */
export function hasUserTrouble(hub: Pick<HubSnapshot, "hub">, session: SessionView | undefined): boolean {
  const trouble = activeTrouble(hub, session);
  if (!trouble || trouble.parentTold || !session) return false;
  if (trouble.kind === "stalled") return !session.ended && session.attention === "waiting";
  return true;
}

/** Whether a session should stay listed in active views (live, or interrupted waiting on the user). */
export function isLiveOrUserTroubled(hub: Pick<HubSnapshot, "hub">, session: SessionView): boolean {
  if (session.attention === "archived" || session.paneUnverified) return false;
  return !session.ended || hasUserTrouble(hub, session);
}

/** Parent role named in the `已告诉 Leader/Keeper` amber note. */
export function parentToldLabel(hub: Pick<HubSnapshot, "sessions">, session: SessionView): "Keeper" | "Leader" {
  if (session.role === "leader") return "Keeper";
  if (session.role === "worker") return "Leader";
  const parent = session.parentId ? hub.sessions.find((s) => s.id === session.parentId) : undefined;
  return parent?.role === "keeper" ? "Keeper" : "Leader";
}

/** Quiet amber status note for a `parent_told` stalled session row or header. */
export function stalledParentToldText(ms: number, parentRole: "Keeper" | "Leader"): string {
  return `${stalledProgressText(ms)} · 已告诉 ${parentRole}`;
}

/** Summary line for a user-facing trouble ask (`12 分钟没有进展` / `工作中中断了 · N 分钟前`). */
export function troubleLineText(trouble: TroubleView, now: number): string {
  const elapsedMs = Math.max(0, now - trouble.sinceMs);
  if (trouble.kind === "stalled") return stalledProgressText(elapsedMs);
  return `工作中中断了 · ${agoFor(elapsedMs)}`;
}

/** Heading when multiple sessions interrupted together (`batch_size > 1`). */
export function batchInterruptedTitle(count: number): string {
  return `herdr 重启，${count} 个会话中断了`;
}

/** Stable batch key for an interrupted trouble when it belongs to a multi-session restart batch. */
export function interruptedBatchKey(trouble: TroubleView | undefined): string | undefined {
  if (!trouble || trouble.kind !== "interrupted") return undefined;
  if (trouble.batchId) return `batch:${trouble.batchId}`;
  if ((trouble.batchSize ?? 0) > 1) return "batch:__unnamed__";
  return undefined;
}
