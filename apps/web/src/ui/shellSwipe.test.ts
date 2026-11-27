import { describe, expect, it } from "vitest";

import { firstStop, pageProgress, settleStrip, stripOffsets, stripPosition, type Strip } from "./shellSwipe";

const phone: Strip = { drawer: 320, page: 400, last: 1 };
const desk: Strip = { drawer: 0, page: 1000, last: 1 };

describe("stripPosition", () => {
  it("follows the finger towards the next page, by the page's width", () => {
    expect(stripPosition(0, -200, phone)).toBe(0.5);
    expect(stripPosition(1, 100, phone)).toBe(0.75);
  });
  it("opens the drawer by the drawer's width", () => {
    expect(stripPosition(0, 160, phone)).toBe(-0.5);
    expect(stripPosition(-1, -320, phone)).toBe(0);
  });
  it("goes one step at most, then moves a third as far", () => {
    expect(stripPosition(0, -600, phone)).toBeCloseTo(1 + (0.5 * 1) / 3);
    // From the home page a right swipe ends at the first page, not in the drawer.
    expect(stripPosition(1, 800, phone)).toBeCloseTo(0 - 1 / 3);
  });
  it("rubber-bands past the ends", () => {
    expect(stripPosition(-1, 90, phone)).toBeCloseTo(-1 - 90 / 320 / 3);
    expect(stripPosition(1, -120, phone)).toBeCloseTo(1 + 0.3 / 3);
    expect(stripPosition(0, 300, desk)).toBeCloseTo(-0.1);
  });
});

describe("settleStrip", () => {
  it("commits a fling either way, one step", () => {
    expect(settleStrip({ rest: 0, position: 0.1, velocity: -400, strip: phone })).toBe(1);
    expect(settleStrip({ rest: 0, position: -0.1, velocity: 400, strip: phone })).toBe(-1);
    expect(settleStrip({ rest: 1, position: 0.9, velocity: 400, strip: phone })).toBe(0);
  });
  it("commits past half a step, else goes back", () => {
    expect(settleStrip({ rest: 0, position: 0.6, velocity: 0, strip: phone })).toBe(1);
    expect(settleStrip({ rest: 0, position: 0.4, velocity: 0, strip: phone })).toBe(0);
    expect(settleStrip({ rest: 0, position: -0.55, velocity: 0, strip: phone })).toBe(-1);
  });
  it("never leaves the strip", () => {
    expect(settleStrip({ rest: 1, position: 1.2, velocity: -900, strip: phone })).toBe(1);
    expect(settleStrip({ rest: 0, position: -0.2, velocity: 900, strip: desk })).toBe(0);
  });
});

describe("stripOffsets", () => {
  it("hides the drawer off the left on the pages", () => {
    expect(stripOffsets(0, phone)).toEqual({ outer: -320, inner: -0 });
    expect(stripOffsets(1, phone)).toEqual({ outer: -320, inner: -400 });
  });
  it("brings the drawer in with the pages pushed aside", () => {
    expect(stripOffsets(-1, phone)).toEqual({ outer: 0, inner: -0 });
    expect(stripOffsets(-0.5, phone)).toEqual({ outer: -160, inner: -0 });
  });
  it("has one track without a drawer", () => {
    expect(stripOffsets(0.5, desk)).toEqual({ outer: 0, inner: -500 });
  });
});

describe("the drawer over the page it came in from", () => {
  it("keeps that page under the drawer while it slides", () => {
    expect(stripOffsets(-1, phone, 1)).toEqual({ outer: 0, inner: -400 });
    expect(stripOffsets(-0.5, phone, 1)).toEqual({ outer: -160, inner: -400 });
    // Put away: the same place as resting on that page.
    expect(stripOffsets(0, phone, 1)).toEqual(stripOffsets(1, phone));
  });
  it("keeps the switch on that page", () => {
    expect(pageProgress(-1, phone, 1)).toBe(1);
    expect(pageProgress(-0.3, phone, 1)).toBe(1);
  });
});

describe("pageProgress and firstStop", () => {
  it("keeps the switch on the pages", () => {
    expect(pageProgress(-0.7, phone)).toBe(0);
    expect(pageProgress(0.3, phone)).toBe(0.3);
    expect(pageProgress(1.2, phone)).toBe(1);
  });
  it("starts at the drawer when there is one", () => {
    expect(firstStop(phone)).toBe(-1);
    expect(firstStop(desk)).toBe(0);
  });
});
