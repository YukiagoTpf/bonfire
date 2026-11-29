// One followed session as this page holds it (docs/protocol.md §6): the
// hub's turns, the items fetched for them, and what the agent is writing.
// Pure functions over plain data, as iOS's SessionModel.handle; tests in
// sessionData.test.ts.

import type { LiveTail, SessionItems, SessionSnapshot, TurnsPage } from "@/protocol/bonfire/v1/client_pb";
import type { Item, Turn } from "@/protocol/bonfire/v1/types_pb";

/** How many latest turns the hub puts in a fresh SessionSnapshot (internal/hub/daemons.go). */
const SNAPSHOT_TURNS = 20;

export interface SessionData {
  /** A snapshot came. */
  loaded: boolean;
  /** The transcript the turns come from (§6.2). */
  history: string;
  /** Oldest first. */
  turns: Turn[];
  /** Older turns may still exist on the hub before turns[0] (§6.3). */
  hasEarlier: boolean;
  /** Eager item fetching hit its page cap and older loaded turns still miss items. */
  itemsCapped: boolean;
  /** By seq. */
  items: ReadonlyMap<number, Item>;
  /** The last seq the items are known up to without a hole, from where they began here; 0: none yet. */
  itemsTo: number;
  /** What the agent is writing now; cleared by an empty one (§6.4). */
  live?: LiveTail;
  /** Nobody watches it now, so nothing updates it: kept to resume from, not drawn. A snapshot makes it fresh. */
  stale?: boolean;
}

export const EMPTY_SESSION: SessionData = { loaded: false, history: "", turns: [], hasEarlier: false, itemsCapped: false, items: new Map(), itemsTo: 0 };

/** Upserts turns by id and keeps them in order. */
export function mergeTurns(old: readonly Turn[], fresh: readonly Turn[]): Turn[] {
  if (fresh.length === 0) return [...old];
  const byId = new Map<string, Turn>();
  for (const t of old) byId.set(t.turnId, t);
  for (const t of fresh) byId.set(t.turnId, t);
  return [...byId.values()].sort((a, b) => Number(a.seqFrom - b.seqFrom));
}

/** The snapshot after a subscription: a rewritten transcript starts over (§6.2). */
export function applySnapshot(data: SessionData, snap: SessionSnapshot): SessionData {
  const fresh = snap.rewritten || !data.loaded;
  const turns = mergeTurns(fresh ? [] : data.turns, snap.turns);
  const oldest = turns[0];
  const hasEarlier = fresh ? turns.length >= SNAPSHOT_TURNS || (oldest !== undefined && oldest.seqFrom > 1n) : data.hasEarlier;
  return {
    loaded: true,
    history: snap.history,
    turns,
    hasEarlier,
    itemsCapped: snap.rewritten ? false : data.itemsCapped,
    items: snap.rewritten ? new Map() : data.items,
    itemsTo: snap.rewritten ? 0 : data.itemsTo,
    // What is being written comes after the snapshot.
    live: undefined,
    stale: false,
  };
}

/** An older page of turns from TurnsPageRequest (§6.3); ignores a page from another history. */
export function applyTurnsPage(data: SessionData, page: TurnsPage): SessionData {
  if (page.history && data.history && page.history !== data.history) return data;
  return {
    ...data,
    turns: mergeTurns(data.turns, page.turns),
    hasEarlier: page.hasMore,
  };
}

export function setItemsCapped(data: SessionData, itemsCapped: boolean): SessionData {
  return data.itemsCapped === itemsCapped ? data : { ...data, itemsCapped };
}

export function applyTurns(data: SessionData, turns: readonly Turn[]): SessionData {
  return { ...data, turns: mergeTurns(data.turns, turns) };
}

/**
 * Items in; duplicates by seq are the same item. `frontier`: they are the
 * newest (pushed, or filling a hole), so they move itemsTo; earlier turns'
 * items fetched for show do not.
 */
export function addItems(data: SessionData, items: readonly Item[], frontier = true): SessionData {
  if (items.length === 0) return data;
  const next = new Map(data.items);
  for (const item of items) next.set(Number(item.seq), item);
  if (!frontier) return { ...data, items: next };
  let to = data.itemsTo;
  if (to === 0) to = Math.min(...items.map((i) => Number(i.seq))) - 1;
  while (next.has(to + 1)) to++;
  return { ...data, items: next, itemsTo: to };
}

/**
 * A batch of items as the hub pushed it, and the seq to fill a hole
 * from when there is one (§6.2): a batch that starts past the next seq
 * means some went missing.
 */
export function applyItems(data: SessionData, batch: SessionItems): { data: SessionData; gapAfter?: number } {
  const from = Number(batch.fromSeq);
  const hole = data.itemsTo > 0 && from > data.itemsTo + 1 ? data.itemsTo : undefined;
  const next = addItems(data, batch.items);
  if (hole !== undefined) return { data: next, gapAfter: hole };
  if (batch.moreAfter) return { data: next, gapAfter: Math.max(next.itemsTo, ...batch.items.map((i) => Number(i.seq))) };
  return { data: next };
}

export function applyLive(data: SessionData, tail: LiveTail): SessionData {
  const empty = !tail.text && !tail.thinking && !tail.toolOutput && !tail.suggestion;
  return { ...data, live: empty ? undefined : tail };
}

/** Where to pick up after a drop: the hub sends what changed, not the latest turns again (§6.2, F14). */
export function resumePoint(data: SessionData): { since: bigint; history: string } | undefined {
  if (!data.loaded || !data.history) return undefined;
  const last = data.turns.reduce((max, t) => (t.seqTo > max ? t.seqTo : max), 0n);
  return last > 0n ? { since: last, history: data.history } : undefined;
}

/** The turns whose items are not here yet, newest first, as seq ranges. */
export function missingItems(data: SessionData): Array<{ from: number; to: number }> {
  const out: Array<{ from: number; to: number }> = [];
  for (const t of [...data.turns].reverse()) {
    if (t.abandoned) continue;
    const a = Number(t.seqFrom);
    const b = Number(t.seqTo);
    if (a === 0 || b < a) continue;
    if (data.items.has(a) && data.items.has(b)) continue;
    out.push({ from: a, to: b });
  }
  return out;
}
