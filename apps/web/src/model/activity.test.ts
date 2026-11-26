import { describe, expect, it } from "vitest";

import { activityText, currentActivity } from "./activity";
import { elapsed } from "./format";
import type { Block, TurnView } from "./types";

const turn = (...blocks: Block[]): TurnView => ({ id: "t", cause: "you", prompt: "", startedAt: 0, state: "running", blocks });

// ui-guidelines 9.7: one line says what the running turn does, from its latest step still going.
describe("currentActivity", () => {
  it("names the running command and when it started", () => {
    const now = turn({ kind: "tools", id: "b", calls: [{ id: "c", kind: "run", summary: "npm test", running: true, startedAt: 5 }] });
    expect(currentActivity(now)).toEqual({ verb: "跑", subject: "npm test", since: 5 });
  });
  it("counts files being read", () => {
    const reading = turn({
      kind: "tools",
      id: "b",
      calls: [
        { id: "1", kind: "read", summary: "a.ts" },
        { id: "2", kind: "read", summary: "b.ts" },
        { id: "3", kind: "read", summary: "c.ts", running: true },
      ],
    });
    expect(activityText(currentActivity(reading))).toBe("读 3 个文件");
  });
  it("says 正在写 while text streams, even after a running tool", () => {
    const writing = turn(
      { kind: "tools", id: "b", calls: [{ id: "c", kind: "run", summary: "npm test", running: true }] },
      { kind: "text", id: "t", text: "跑着呢", streaming: true },
    );
    expect(currentActivity(writing).verb).toBe("正在写");
  });
  it("looks past words the user put in", () => {
    const steered = turn(
      { kind: "thinking", id: "th", text: "", seconds: 2, streaming: true },
      { kind: "interjection", id: "i", text: "顺便看看 README" },
    );
    expect(currentActivity(steered).verb).toBe("思考中");
  });
  it("is 思考中 between steps", () => {
    expect(currentActivity(turn({ kind: "text", id: "t", text: "好" })).verb).toBe("思考中");
  });
});

describe("elapsed", () => {
  it("writes seconds, then minutes and seconds, then hours (11.7)", () => {
    expect(elapsed(12_400)).toBe("12 秒");
    expect(elapsed(63_000)).toBe("1 分 3 秒");
    expect(elapsed(3_720_000)).toBe("1 小时 2 分");
  });
});
