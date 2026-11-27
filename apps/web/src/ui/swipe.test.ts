import { describe, expect, it } from "vitest";

import { canScrollFurther, lockAxis, velocityOf } from "./swipe";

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

const metrics = (scrollLeft: number) => ({ scrollLeft, scrollWidth: 1000, clientWidth: 400 });

describe("canScrollFurther", () => {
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
