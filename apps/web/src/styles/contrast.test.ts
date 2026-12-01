import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";

// ui-guidelines 4.4: body and secondary text at least 4.5:1 on every
// surface they sit on, on both themes. Reads tokens.css itself, so a
// changed value is checked as written.

const css = readFileSync(fileURLToPath(new URL("./tokens.css", import.meta.url)), "utf8");

function block(selector: string): Record<string, string> {
  const start = css.indexOf(`${selector} {`);
  if (start < 0) throw new Error(`no ${selector} block in tokens.css`);
  const body = css.slice(start, css.indexOf("\n}", start));
  const vars: Record<string, string> = {};
  for (const match of body.matchAll(/--([\w-]+):\s*(#[0-9a-f]{6}|rgb\(\d+ \d+ \d+ \/ [\d.]+\));/giu)) vars[match[1] as string] = match[2] as string;
  return vars;
}

/** Paints an ink overlay (`rgb(r g b / a)`) over an opaque colour, as the screen would. */
function over(color: string, base: string): string {
  const m = /^rgb\((\d+) (\d+) (\d+) \/ ([\d.]+)\)$/u.exec(color);
  if (!m) return color;
  const alpha = Number(m[4]);
  const hex = [1, 2, 3]
    .map((i) => {
      const under = Number.parseInt(base.slice(1 + (i - 1) * 2, 3 + (i - 1) * 2), 16);
      const mixed = Math.round(Number(m[i]) * alpha + under * (1 - alpha));
      return mixed.toString(16).padStart(2, "0");
    })
    .join("");
  return `#${hex}`;
}

/** Hover and selected are overlays: check them on the page and on the sidebar's sunken step. */
function resolve(vars: Record<string, string>): Record<string, string> {
  const out = { ...vars };
  for (const name of ["hover", "selected"]) {
    out[name] = over(vars[name] as string, vars["bg"] as string);
    out[`${name}-on-sunken`] = over(vars[name] as string, vars["surface-sunken"] as string);
    out[`${name}-on-raised`] = over(vars[name] as string, vars["surface-raised"] as string);
  }
  return out;
}

const light = resolve(block(":root"));
const dark = resolve({ ...block(":root"), ...block(':root[data-theme="dark"]') });

function luminance(hex: string): number {
  const channel = (i: number) => {
    const c = Number.parseInt(hex.slice(1 + i * 2, 3 + i * 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(0) + 0.7152 * channel(1) + 0.0722 * channel(2);
}

export function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
  return (hi + 0.05) / (lo + 0.05);
}

const SURFACES = [
  "bg",
  "surface",
  "surface-raised",
  "surface-sunken",
  "hover",
  "selected",
  "hover-on-sunken",
  "selected-on-sunken",
  "hover-on-raised",
  "selected-on-raised",
];

// [text token, surfaces it must read on, minimum]
const PAIRS: Array<[string, string[], number]> = [
  ["text", SURFACES, 4.5],
  ["text-secondary", SURFACES, 4.5],
  ["waiting-text", ["bg", "surface", "surface-raised"], 4.5],
  ["working-text", ["bg", "surface", "surface-raised"], 4.5],
  ["new-text", ["bg", "surface", "surface-raised"], 4.5],
  ["idle-text", ["bg", "surface"], 4.5],
  ["danger", ["bg", "surface", "surface-raised"], 4.5],
  ["warning", ["bg", "surface", "surface-raised"], 4.5],
  ["link", ["bg", "surface", "surface-sunken"], 4.5],
  // Chat bubbles: the agent's words, its secondary lines and links read on both.
  ["text", ["bubble-out", "bubble-in"], 4.5],
  ["text-secondary", ["bubble-out", "bubble-in"], 4.5],
  ["link", ["bubble-out", "bubble-in"], 4.5],
  ["diff-added", ["surface"], 4.5],
  ["diff-removed", ["surface"], 4.5],
  ["hl-keyword", ["surface-sunken", "surface"], 4.5],
  ["hl-string", ["surface-sunken", "surface"], 4.5],
  ["hl-number", ["surface-sunken", "surface"], 4.5],
  ["hl-comment", ["surface-sunken", "surface"], 4.5],
  ["hl-function", ["surface-sunken", "surface"], 4.5],
  ["hl-type", ["surface-sunken", "surface"], 4.5],
  ["hl-variable", ["surface-sunken", "surface"], 4.5],
  ["hl-meta", ["surface-sunken", "surface"], 4.5],
  ["hl-addition", ["surface-sunken", "surface"], 4.5],
  ["hl-deletion", ["surface-sunken", "surface"], 4.5],
  ["text", ["diff-added-bg", "diff-removed-bg", "waiting-tint", "working-tint", "new-tint"], 4.5],
  ["on-ink", ["ink"], 4.5],
  ["on-danger", ["danger"], 4.5],
  ["on-danger-solid", ["danger-solid", "danger-solid-hover"], 4.5],
  ["on-badge", ["badge"], 4.5],
  // A white folder on the project colour is a graphic: 3:1 (WCAG 1.4.11).
  ["on-project", ["project-0", "project-1", "project-2", "project-3", "project-4", "project-5", "project-6", "project-7", "project-8", "project-9"], 3],
];

describe.each([
  ["light", light],
  ["dark", dark],
])("%s theme", (_name, vars) => {
  for (const [fg, backgrounds, min] of PAIRS) {
    for (const bg of backgrounds) {
      it(`${fg} on ${bg} ≥ ${min}:1`, () => {
        const a = vars[fg];
        const b = vars[bg];
        expect(a, `--${fg}`).toBeDefined();
        expect(b, `--${bg}`).toBeDefined();
        expect(contrast(a as string, b as string)).toBeGreaterThanOrEqual(min);
      });
    }
  }
});

describe("contrast()", () => {
  it("matches the WCAG examples", () => {
    expect(contrast("#000000", "#ffffff")).toBeCloseTo(21, 5);
    expect(contrast("#ffffff", "#ffffff")).toBeCloseTo(1, 5);
    // ui-guidelines 4.1: the badge red is dark enough under white digits.
    expect(contrast("#ffffff", "#c4282e")).toBeGreaterThanOrEqual(4.5);
  });
});
