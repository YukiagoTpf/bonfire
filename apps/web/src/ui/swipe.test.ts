import { describe, expect, it } from "vitest";

import { canScrollFurther, dragOffset, lockAxis, settle, velocityOf } from "./swipe";

describe("lockAxis", () => {
  it("waits inside the 12 px dead zone", () => {
    expect(lockAxis(0, 0)).toBe("pending");
    expect(lockAxis(-8, 8)).toBe("pending");
    expect(lockAxis(-11.9, 0)).toBe("pending");
  });
  it("locks sideways within 30° of the horizontal, either way", () => {
    expect(lockAxis(-12, 0)).toBe("horizontal");
    expect(lockAxis(20, 0)).toBe("horizontal");
    // tan(29°) ≈ 0.554, tan(31°) ≈ 0.601
    expect(lockAxis(-100, 55)).toBe("horizontal");
    expect(lockAxis(-100, 61)).toBe("vertical");
  });
  it("leaves a vertical drag to the scroll", () => {
    expect(lockAxis(3, 20)).toBe("vertical");
    expect(lockAxis(-10, -10)).toBe("vertical");
  });
});

describe("dragOffset", () => {
  const width = 400;
  it("follows the finger between the pages", () => {
    expect(dragOffset(-150, false, width)).toBe(-150);
    expect(dragOffset(150, true, width)).toBe(-250);
  });
  it("moves a third as far past the ends", () => {
    expect(dragOffset(90, false, width)).toBe(30);
    expect(dragOffset(-90, true, width)).toBe(-430);
    expect(dragOffset(-460, false, width)).toBe(-420);
  });
});

describe("settle", () => {
  const width = 400;
  it("springs back under half the width when slow", () => {
    expect(settle({ open: false, dx: -199, velocity: -100, width })).toBe(false);
    expect(settle({ open: true, dx: 199, velocity: 100, width })).toBe(true);
  });
  it("commits past half the width", () => {
    expect(settle({ open: false, dx: -200, velocity: 0, width })).toBe(true);
    expect(settle({ open: true, dx: 200, velocity: 0, width })).toBe(false);
  });
  it("commits on a fling of 300 px/s however short", () => {
    expect(settle({ open: false, dx: -30, velocity: -300, width })).toBe(true);
    expect(settle({ open: true, dx: 30, velocity: 320, width })).toBe(false);
  });
  it("a fling back undoes a long drag", () => {
    expect(settle({ open: false, dx: -300, velocity: 400, width })).toBe(false);
    expect(settle({ open: true, dx: 300, velocity: -400, width })).toBe(true);
  });
  it("a swipe the wrong way at an end stays put", () => {
    expect(settle({ open: false, dx: 250, velocity: 50, width })).toBe(false);
    expect(settle({ open: true, dx: -250, velocity: -50, width })).toBe(true);
  });
});

describe("velocityOf", () => {
  it("is 0 without two samples", () => {
    expect(velocityOf([])).toBe(0);
    expect(velocityOf([{ x: 10, t: 0 }])).toBe(0);
  });
  it("measures the last 100 ms only", () => {
    const samples = [
      { x: 300, t: 0 },
      { x: 290, t: 200 },
      { x: 260, t: 250 },
      { x: 230, t: 300 },
    ];
    // from t=200 to t=300: -60 px in 100 ms
    expect(velocityOf(samples)).toBe(-600);
  });
});

describe("canScrollFurther", () => {
  const metrics = (scrollLeft: number) => ({ scrollLeft, scrollWidth: 1000, clientWidth: 400 });
  it("scrolls content first while it can go that way", () => {
    expect(canScrollFurther(metrics(0), -20)).toBe(true);
    expect(canScrollFurther(metrics(300), 20)).toBe(true);
  });
  it("hands over at its end", () => {
    expect(canScrollFurther(metrics(600), -20)).toBe(false);
    expect(canScrollFurther(metrics(0), 20)).toBe(false);
  });
  it("content that fits never takes the swipe", () => {
    expect(canScrollFurther({ scrollLeft: 0, scrollWidth: 400, clientWidth: 400 }, -20)).toBe(false);
  });
});
