import { describe, expect, it } from "vitest";

import { processSummary, segments, stepTime } from "./process";
import type { Block } from "./types";

const text = (id: string): Block => ({ kind: "text", id, text: id });
const thinking = (id: string, seconds: number): Block => ({ kind: "thinking", id, text: "", seconds });

describe("segments", () => {
  it("folds each run of thinking and tools between two messages into one", () => {
    const blocks: Block[] = [
      thinking("th1", 2),
      { kind: "tools", id: "tools1", calls: [{ id: "r", kind: "run", summary: "npm test" }] },
      text("a"),
      { kind: "tools", id: "tools2", calls: [{ id: "x", kind: "read", summary: "a.ts" }] },
      { kind: "interjection", id: "i", text: "顺便" },
      thinking("th2", 1),
      text("b"),
    ];
    expect(segments(blocks).map((s) => (s.kind === "process" ? `P(${s.blocks.map((b) => b.id).join(",")})` : s.block.id))).toEqual([
      "P(th1,tools1)",
      "a",
      "P(tools2)",
      "i",
      "P(th2)",
      "b",
    ]);
  });
});

describe("processSummary", () => {
  it("counts by kind in the apps' words, with edits' lines, failures and time", () => {
    const summary = processSummary([
      { kind: "thinking", id: "th", text: "", seconds: 3 },
      {
        kind: "tools",
        id: "t",
        calls: [
          { id: "1", kind: "run", summary: "npm test", failed: true, startedAt: 0, endedAt: 60_000 },
          { id: "2", kind: "read", summary: "a.ts" },
          { id: "3", kind: "read", summary: "b.ts" },
          { id: "4", kind: "edit", summary: "a.ts", added: 3, removed: 1 },
          { id: "5", kind: "run", summary: "npm run lint" },
        ],
      },
    ]);
    expect(summary.parts).toEqual(["思考 1", "跑命令 2", "读文件 2", "改代码 1 +3 −1"]);
    expect(summary.failed).toBe(1);
    expect(summary.ms).toBe(63_000);
  });
  it("writes a step's time only from a second up", () => {
    expect(stepTime(400)).toBe("");
    expect(stepTime(63_000)).toBe("1 分 3 秒");
  });
});
