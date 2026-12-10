import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";

const tokensCss = readFileSync(fileURLToPath(new URL("./tokens.css", import.meta.url)), "utf8");
const motionCss = readFileSync(fileURLToPath(new URL("./motion.css", import.meta.url)), "utf8");

describe("Motion tokens and utilities (design-system 5.1, 5.2)", () => {
  it("defines exact duration scale, 0.65-0.75x exits, and 120 ms reduced fade", () => {
    expect(tokensCss).toContain("--duration-instant: 80ms;");
    expect(tokensCss).toContain("--duration-fast: 140ms;");
    expect(tokensCss).toContain("--duration-base: 220ms;");
    expect(tokensCss).toContain("--duration-slow: 340ms;");
    expect(tokensCss).toContain("--duration-expressive: 420ms;");
    expect(tokensCss).toContain("--duration-exit-fast: 100ms;");
    expect(tokensCss).toContain("--duration-exit-base: 150ms;");
    expect(tokensCss).toContain("--duration-exit-slow: 240ms;");
    expect(tokensCss).toContain("--duration-reduced: 120ms;");
  });

  it("uses real linear() spring curves for snappy and bouncy and fixes --ease-spring", () => {
    const snappy = /--ease-snappy:\s*([^;]+);/u.exec(tokensCss)?.[1];
    const bouncy = /--ease-bouncy:\s*([^;]+);/u.exec(tokensCss)?.[1];
    const spring = /--ease-spring:\s*([^;]+);/u.exec(tokensCss)?.[1];
    const standard = /--ease-standard:\s*([^;]+);/u.exec(tokensCss)?.[1];

    expect(snappy).toMatch(/^linear\(/u);
    expect(bouncy).toMatch(/^linear\(/u);
    expect(spring).toBe(snappy);
    expect(spring).not.toBe(standard);
    expect(tokensCss).toContain("--ease-out: cubic-bezier(0.22, 1, 0.36, 1);");
    expect(tokensCss).toContain("--ease-in: cubic-bezier(0.4, 0, 1, 1);");
    expect(tokensCss).toContain("--ease-sheet: cubic-bezier(0.32, 0.72, 0, 1);");
  });

  it("supports side-aware popup entrance offsets for all four sides", () => {
    expect(motionCss).toContain('&[data-side="top"][data-starting-style]');
    expect(motionCss).toContain('&[data-side="bottom"][data-starting-style]');
    expect(motionCss).toContain('&[data-side="right"][data-starting-style]');
    expect(motionCss).toContain('&[data-side="left"][data-starting-style]');
  });

  it("covers every motion utility in the reduced-motion block without stale classes", () => {
    const utilities = [...motionCss.matchAll(/@utility (motion-[\w-]+)/gu)].map((m) => m[1] as string);
    expect(utilities.length).toBeGreaterThanOrEqual(10);

    const reduceStart = motionCss.indexOf("@media (prefers-reduced-motion: reduce)");
    expect(reduceStart).toBeGreaterThan(-1);
    const reduceBlock = motionCss.slice(reduceStart);

    for (const name of utilities) {
      if (name === "motion-stream-in") continue; // opacity-only already
      expect(reduceBlock, `${name} must be covered under reduced motion`).toContain(`.${name}`);
    }
    expect(reduceBlock).not.toContain(".motion-view");
    expect(reduceBlock).toContain(':root[data-motion-reduce="true"]');
  });
});
