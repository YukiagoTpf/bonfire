import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { LiveTailSchema, SessionItemsSchema, SessionSnapshotSchema, TurnsPageSchema } from "@/protocol/bonfire/v1/client_pb";
import { ItemSchema, TurnSchema } from "@/protocol/bonfire/v1/types_pb";

import { addItems, applyItems, applyLive, applySnapshot, applyTurns, applyTurnsPage, EMPTY_SESSION, missingItems, resumePoint } from "./sessionData";

const turn = (id: string, from: number, to: number) => create(TurnSchema, { turnId: id, seqFrom: BigInt(from), seqTo: BigInt(to) });
const items = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => create(ItemSchema, { seq: BigInt(from + i) }));
const snapshot = (turns: ReturnType<typeof turn>[], rewritten = false) => create(SessionSnapshotSchema, { history: "h1", turns, rewritten });

describe("session data", () => {
  it("merges turns by id in order; a rewritten snapshot starts over", () => {
    let d = applySnapshot(EMPTY_SESSION, snapshot([turn("b", 6, 9), turn("a", 1, 5)]));
    expect(d.turns.map((t) => t.turnId)).toEqual(["a", "b"]);
    d = applyTurns(d, [turn("b", 6, 12), turn("c", 13, 14)]);
    expect(d.turns.map((t) => [t.turnId, Number(t.seqTo)])).toEqual([["a", 5], ["b", 12], ["c", 14]]);
    d = addItems(d, items(1, 3));
    d = applySnapshot(d, snapshot([turn("x", 1, 2)], true));
    expect(d.turns.map((t) => t.turnId)).toEqual(["x"]);
    expect(d.items.size).toBe(0);
  });

  it("resumes from the last turn's seq and the history (§6.2)", () => {
    expect(resumePoint(EMPTY_SESSION)).toBeUndefined();
    const d = applySnapshot(EMPTY_SESSION, snapshot([turn("a", 1, 5), turn("b", 6, 9)]));
    expect(resumePoint(d)).toEqual({ since: 9n, history: "h1" });
  });

  it("finds a hole in the pushed items and asks after the last one it has", () => {
    let d = applySnapshot(EMPTY_SESSION, snapshot([turn("a", 1, 20)]));
    d = applyItems(d, create(SessionItemsSchema, { fromSeq: 5n, toSeq: 8n, items: items(5, 8) })).data;
    expect(d.itemsTo).toBe(8);
    expect(applyItems(d, create(SessionItemsSchema, { fromSeq: 9n, items: items(9, 9) })).gapAfter).toBeUndefined();
    const { data, gapAfter } = applyItems(d, create(SessionItemsSchema, { fromSeq: 12n, items: items(12, 13) }));
    expect(gapAfter).toBe(8);
    expect(data.itemsTo).toBe(8);
    expect(applyItems(d, create(SessionItemsSchema, { fromSeq: 9n, items: items(9, 10), moreAfter: true, backlog: true })).gapAfter).toBe(10);
  });

  it("earlier turns' items do not move the frontier", () => {
    let d = applySnapshot(EMPTY_SESSION, snapshot([turn("a", 1, 4), turn("b", 5, 9)]));
    d = addItems(d, items(5, 9));
    expect(missingItems(d)).toEqual([{ from: 1, to: 4 }]);
    d = addItems(d, items(1, 4), false);
    expect(d.itemsTo).toBe(9);
    expect(missingItems(d)).toEqual([]);
  });

  it("an empty live tail clears what was being written", () => {
    let d = applyLive(EMPTY_SESSION, create(LiveTailSchema, { text: "half" }));
    expect(d.live?.text).toBe("half");
    d = applyLive(d, create(LiveTailSchema, {}));
    expect(d.live).toBeUndefined();
  });

  it("tracks hasEarlier from snapshot and merges earlier TurnsPage pages", () => {
    const short = applySnapshot(EMPTY_SESSION, snapshot([turn("a", 1, 5)]));
    expect(short.hasEarlier).toBe(false);

    let d = applySnapshot(EMPTY_SESSION, snapshot([turn("c", 21, 25), turn("d", 26, 30)]));
    expect(d.hasEarlier).toBe(true);

    d = applyTurnsPage(d, create(TurnsPageSchema, { history: "h1", turns: [turn("b", 11, 20)], hasMore: true }));
    expect(d.turns.map((t) => t.turnId)).toEqual(["b", "c", "d"]);
    expect(d.hasEarlier).toBe(true);

    // Mismatched history is ignored.
    const same = applyTurnsPage(d, create(TurnsPageSchema, { history: "other", turns: [turn("x", 1, 2)], hasMore: false }));
    expect(same.turns.map((t) => t.turnId)).toEqual(["b", "c", "d"]);
    expect(same.hasEarlier).toBe(true);

    d = applyTurnsPage(d, create(TurnsPageSchema, { history: "h1", turns: [turn("a", 1, 10)], hasMore: false }));
    expect(d.turns.map((t) => t.turnId)).toEqual(["a", "b", "c", "d"]);
    expect(d.hasEarlier).toBe(false);
  });
});
