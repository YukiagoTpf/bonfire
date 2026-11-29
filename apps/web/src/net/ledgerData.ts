// Pure state reducer for one project's subscribed ledger (docs/protocol.md §5.9,
// docs/layout.md §12.7). Kept pure so paging, deduplication, live updates,
// merge redirection and refetch are tested directly (ledgerData.test.ts).

import type { LedgerEntry, LedgerNote, LedgerNoteKind, LedgerSource, ProjectLedgerState } from "@/model/types";
import {
  LedgerNoteKind as PNoteKind,
  LedgerSource as PSource,
  type LedgerEntry as PEntry,
  type LedgerNote as PNote,
  type LedgerNotesReply,
  type LedgerPageReply,
  type LedgerUpdate,
} from "@/protocol/bonfire/v1/ledger_pb";

export const EMPTY_LEDGER: ProjectLedgerState = {
  entries: [],
  moreBefore: false,
  notes: [],
  loaded: false,
};

const SOURCE: Partial<Record<PSource, LedgerSource>> = {
  [PSource.SESSION]: "session",
  [PSource.TASK]: "task",
  [PSource.USER]: "user",
  [PSource.GIT]: "git",
  [PSource.PLUGIN]: "plugin",
};

const NOTE_KIND: Partial<Record<PNoteKind, LedgerNoteKind>> = {
  [PNoteKind.DECISION]: "decision",
  [PNoteKind.CONVENTION]: "convention",
  [PNoteKind.OPEN]: "open",
  [PNoteKind.PITFALL]: "pitfall",
};

export const PROTO_NOTE_KIND: Record<LedgerNoteKind, PNoteKind> = {
  decision: PNoteKind.DECISION,
  convention: PNoteKind.CONVENTION,
  open: PNoteKind.OPEN,
  pitfall: PNoteKind.PITFALL,
};

export function mapLedgerEntry(e: PEntry): LedgerEntry {
  return {
    id: e.id,
    projectId: e.projectId,
    at: Number(e.atMs),
    source: SOURCE[e.source] ?? "session",
    text: e.text,
    ...(e.ref ? { ref: e.ref } : {}),
  };
}

export function mapLedgerNote(n: PNote): LedgerNote {
  return {
    id: n.id,
    projectId: n.projectId,
    kind: NOTE_KIND[n.kind] ?? "decision",
    title: n.title,
    body: n.body,
    reviewed: n.reviewed,
    updatedAt: Number(n.updatedAtMs),
    rev: Number(n.rev),
    ...(n.deleted ? { deleted: true } : {}),
  };
}

/** Dedupes entries by id, keeping the latest payload for a given id while preserving order. */
function dedupeEntries(list: readonly LedgerEntry[]): LedgerEntry[] {
  const byId = new Map<string, LedgerEntry>();
  const order: string[] = [];
  for (const e of list) {
    if (!e.id) continue;
    if (!byId.has(e.id)) order.push(e.id);
    byId.set(e.id, e);
  }
  return order.map((id) => byId.get(id)!);
}

/** Merges new/live entries at the top, deduping by id and ordering newest first. */
function mergeLiveEntries(existing: readonly LedgerEntry[], incoming: readonly LedgerEntry[]): LedgerEntry[] {
  if (incoming.length === 0) return [...existing];
  const byId = new Map<string, LedgerEntry>();
  for (const e of existing) byId.set(e.id, e);
  for (const e of incoming) byId.set(e.id, e);
  return [...byId.values()].sort((a, b) => b.at - a.at || b.id.localeCompare(a.id));
}

function mergeNotes(existing: readonly LedgerNote[], incoming: readonly LedgerNote[]): LedgerNote[] {
  if (incoming.length === 0) return [...existing];
  const byId = new Map(existing.map((n) => [n.id, n]));
  for (const n of incoming) {
    if (n.deleted) byId.delete(n.id);
    else byId.set(n.id, n);
  }
  return [...byId.values()];
}

export function applyLedgerPage(state: ProjectLedgerState, reply: LedgerPageReply, append: boolean, now: number): ProjectLedgerState {
  const mapped = reply.entries.map(mapLedgerEntry);
  const entries = append ? dedupeEntries([...state.entries, ...mapped]) : dedupeEntries(mapped);
  return {
    ...state,
    entries,
    moreBefore: reply.moreBefore,
    loaded: true,
    loading: false,
    error: undefined,
    cachedAt: now,
  };
}

export function applyLedgerNotes(state: ProjectLedgerState, reply: LedgerNotesReply, now: number): ProjectLedgerState {
  const notes = reply.notes.filter((n) => !n.deleted).map(mapLedgerNote);
  return {
    ...state,
    notes,
    loaded: true,
    loading: false,
    error: undefined,
    cachedAt: now,
  };
}

export function applyAddedEntry(state: ProjectLedgerState, entry: PEntry, now: number): ProjectLedgerState {
  return {
    ...state,
    entries: mergeLiveEntries(state.entries, [mapLedgerEntry(entry)]),
    cachedAt: now,
  };
}

export function applySavedNote(state: ProjectLedgerState, note: PNote, now: number): ProjectLedgerState {
  return {
    ...state,
    notes: mergeNotes(state.notes, [mapLedgerNote(note)]),
    cachedAt: now,
  };
}

export function applyLedgerUpdate(
  state: ProjectLedgerState,
  update: LedgerUpdate,
  now: number,
): { state: ProjectLedgerState; needRefetch: boolean; mergedInto?: string } {
  const entries = mergeLiveEntries(state.entries, update.entries.map(mapLedgerEntry));
  const notes = mergeNotes(state.notes, update.notes.map(mapLedgerNote));
  const mergedInto = update.mergedInto || undefined;
  return {
    state: {
      ...state,
      entries,
      notes,
      cachedAt: now,
      ...(mergedInto ? { mergedInto } : {}),
    },
    needRefetch: update.refetch,
    mergedInto,
  };
}
