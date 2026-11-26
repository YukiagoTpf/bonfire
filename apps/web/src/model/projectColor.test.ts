import { describe, expect, it } from "vitest";

import { projectColorIndex } from "./projectColor";

// The same indices as apps/apple/BonfireTests/ProjectsTests.swift
// (avatarsAreStable) and the Android app: one project, one colour.
describe("projectColorIndex", () => {
  it("matches iOS and Android", () => {
    expect(projectColorIndex("bonfire")).toBe(2);
    expect(projectColorIndex(" Bonfire ")).toBe(2);
    expect(projectColorIndex("tidepool")).toBe(1);
    expect(projectColorIndex("~")).toBe(7);
    expect(projectColorIndex("")).toBe(2_166_136_261 % 10);
  });
  it("spreads names over the palette", () => {
    expect(new Set(["a", "b", "c", "d", "e", "f", "g", "h"].map(projectColorIndex)).size).toBeGreaterThan(3);
  });
});
