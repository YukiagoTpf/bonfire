import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import {
  LedgerEntrySchema,
  LedgerNoteKind,
  LedgerNoteSchema,
  LedgerNotesReplySchema,
  LedgerPageReplySchema,
  LedgerSource,
  LedgerUpdateSchema,
} from "@/protocol/bonfire/v1/ledger_pb";

import { applyAddedEntry, applyLedgerNotes, applyLedgerPage, applyLedgerUpdate, applySavedNote, EMPTY_LEDGER } from "./ledgerData";

const NOW = 1_764_000_000_000;

function entry(id: string, atMs: number, text: string, source = LedgerSource.USER, ref = "") {
  return create(LedgerEntrySchema, { id, projectId: "p-1", atMs: BigInt(atMs), source, text, ref });
}

function note(id: string, rev: number, title: string, opts: { kind?: LedgerNoteKind; body?: string; reviewed?: boolean; deleted?: boolean; updatedAtMs?: number } = {}) {
  return create(LedgerNoteSchema, {
    id,
    projectId: "p-1",
    kind: opts.kind ?? LedgerNoteKind.DECISION,
    title,
    body: opts.body ?? "body",
    reviewed: opts.reviewed ?? false,
    updatedAtMs: BigInt(opts.updatedAtMs ?? NOW),
    rev: BigInt(rev),
    deleted: opts.deleted ?? false,
  });
}

describe("ledgerData", () => {
  it("applies initial page and appends older pages while deduping by id", () => {
    const first = applyLedgerPage(
      EMPTY_LEDGER,
      create(LedgerPageReplySchema, {
        entries: [entry("e-3", NOW, "third"), entry("e-2", NOW - 1000, "second")],
        moreBefore: true,
      }),
      false,
      NOW,
    );
    expect(first.loaded).toBe(true);
    expect(first.moreBefore).toBe(true);
    expect(first.entries.map((e) => e.id)).toEqual(["e-3", "e-2"]);

    const paged = applyLedgerPage(
      first,
      create(LedgerPageReplySchema, {
        entries: [entry("e-2", NOW - 1000, "second dup"), entry("e-1", NOW - 2000, "first")],
        moreBefore: false,
      }),
      true,
      NOW + 100,
    );
    expect(paged.moreBefore).toBe(false);
    expect(paged.entries.map((e) => e.id)).toEqual(["e-3", "e-2", "e-1"]);
  });

  it("merges live LedgerUpdate entries deduped by id, upserts and deletes notes, and surfaces mergedInto and refetch", () => {
    let state = applyLedgerPage(
      EMPTY_LEDGER,
      create(LedgerPageReplySchema, { entries: [entry("e-1", NOW - 1000, "old")], moreBefore: false }),
      false,
      NOW,
    );
    state = applyLedgerNotes(state, create(LedgerNotesReplySchema, { notes: [note("n-1", 1, "v1"), note("n-2", 1, "keep")] }), NOW);

    const added = applyAddedEntry(state, entry("e-2", NOW, "manual"), NOW);
    expect(added.entries.map((e) => e.id)).toEqual(["e-2", "e-1"]);

    // Live broadcast echoes e-2 and adds e-3; updates n-1 and deletes n-2.
    const upd = applyLedgerUpdate(
      added,
      create(LedgerUpdateSchema, {
        projectId: "p-1",
        entries: [entry("e-2", NOW, "manual"), entry("e-3", NOW + 500, "newest")],
        notes: [note("n-1", 2, "v2", { reviewed: true }), note("n-2", 2, "keep", { deleted: true })],
        refetch: true,
      }),
      NOW + 500,
    );
    expect(upd.needRefetch).toBe(true);
    expect(upd.mergedInto).toBeUndefined();
    expect(upd.state.entries.map((e) => e.id)).toEqual(["e-3", "e-2", "e-1"]);
    expect(upd.state.notes.map((n) => `${n.id}@${n.rev}:${n.title}`)).toEqual(["n-1@2:v2"]);

    const saved = applySavedNote(upd.state, note("n-3", 1, "new note", { reviewed: true }), NOW + 600);
    expect(saved.notes.map((n) => n.id)).toContain("n-3");

    const merged = applyLedgerUpdate(
      saved,
      create(LedgerUpdateSchema, { projectId: "p-1", mergedInto: "p-target" }),
      NOW + 700,
    );
    expect(merged.mergedInto).toBe("p-target");
    expect(merged.state.mergedInto).toBe("p-target");
  });
});
