import { describe, expect, it } from "vitest";

import { steadyOrder } from "./steady";

// ui-guidelines 7.10: a row keeps its place; changes in state only change its words.
describe("steadyOrder", () => {
  it("keeps the shown order even when the new data is sorted differently", () => {
    expect(steadyOrder(["a", "b", "c"], ["c", "a", "b"])).toEqual(["a", "b", "c"]);
  });
  it("drops rows that left and adds new ones after the rest", () => {
    expect(steadyOrder(["a", "b", "c"], ["d", "c", "a"])).toEqual(["a", "c", "d"]);
  });
  it("starts from the data's order", () => {
    expect(steadyOrder([], ["b", "a"])).toEqual(["b", "a"]);
  });
});
