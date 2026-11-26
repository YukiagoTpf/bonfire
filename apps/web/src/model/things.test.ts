import { describe, expect, it } from "vitest";

import { groupThings, openByDefault, resultLines } from "./things";
import type { TurnView } from "./types";

const turn = (id: string, cause: TurnView["cause"], extra: Partial<TurnView> = {}): TurnView => ({
  id,
  cause,
  prompt: `${id} prompt`,
  startedAt: 1,
  endedAt: 2,
  state: "done",
  blocks: [],
  ...extra,
});

// docs/layout.md 11.3: a thing is your turn plus what follows without you.
describe("groupThings", () => {
  it("starts a thing at each of your turns and folds the rest into it", () => {
    const things = groupThings([turn("a", "you"), turn("b", "background"), turn("c", "wake"), turn("d", "you"), turn("e", "continue")], "solo");
    expect(things.map((t) => t.turns.map((x) => x.id))).toEqual([["a", "b", "c"], ["d", "e"]]);
  });

  it("makes turns before your first words a thing of their own, titled by who sent the task", () => {
    expect(groupThings([turn("a", "team"), turn("b", "you")], "leader")[0]?.title).toBe("Keeper 派的任务");
    expect(groupThings([turn("a", "team")], "worker")[0]?.title).toBe("Leader 派的任务");
  });

  it("titles your thing by the digest's first half, else your first line", () => {
    expect(groupThings([turn("a", "you", { digest: "改超时 → 改好了" })], "solo")[0]?.title).toBe("改超时");
    expect(groupThings([turn("a", "you", { prompt: "第一行\n第二行" })], "solo")[0]?.title).toBe("第一行");
  });

  it("marks a thing running while any turn runs", () => {
    const [thing] = groupThings([turn("a", "you"), turn("b", "continue", { state: "running", endedAt: undefined })], "solo");
    expect(thing?.running).toBe(true);
    expect(thing?.endedAt).toBeUndefined();
  });
});

describe("resultLines and openByDefault", () => {
  it("keeps the last three results and counts the rest", () => {
    const turns = ["a", "b", "c", "d", "e"].map((id, i) => turn(id, i === 0 ? "you" : "background", { digest: `x → ${id} done` }));
    const [thing] = groupThings(turns, "solo");
    const { lines, more } = resultLines(thing!);
    expect(lines.map((l) => l.text)).toEqual(["c done", "d done", "e done"]);
    expect(more).toBe(2);
  });

  it("opens the last two things", () => {
    const things = groupThings([turn("a", "you"), turn("b", "you"), turn("c", "you")], "solo");
    expect([...openByDefault(things)]).toEqual(["b", "c"]);
  });
});
