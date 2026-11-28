import { describe, expect, it } from "vitest";

import { modelName } from "./format";

// E4: the model as iOS shows it (Controls.swift modelName), a gateway's provider in front taken off first.
describe("modelName", () => {
  it("reads Claude's ids as their names", () => {
    expect(modelName("claude-opus-5-5[1m]")).toBe("Opus 5.5 · 1M");
    expect(modelName("claude-sonnet-5-5-20261101")).toBe("Sonnet 5.5");
  });
  it("takes a provider off the front", () => {
    expect(modelName("gw-plugin/claude-opus-5-5")).toBe("Opus 5.5");
    expect(modelName("deepseek/deepseek-v4-pro")).toBe("deepseek-v4-pro");
  });
  it("leaves the others as they are", () => {
    expect(modelName("gpt-6-luna")).toBe("gpt-6-luna");
    expect(modelName("Opus 5.5")).toBe("Opus 5.5");
  });
});
