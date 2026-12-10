import { defineRule, type ESTree } from "@oxlint/plugins";

import { classUtilities, stringOf } from "./class-utilities.ts";

// Spacing comes from one scale (ui-guidelines 2.4): 2, 4, 6, 8, 12, 16,
// 24, 32 px. With Tailwind's 4 px step that is 0.5, 1, 1.5, 2, 3, 4, 6, 8,
// plus 0. Padding, margin, gap and space-between with any other step, a
// 1 px `px`, or a value in brackets or parentheses are reported, whatever
// the variant in front (`sm:`, `pointer-coarse:`, `before:`).
const SCALE = new Set(["0", "0.5", "1", "1.5", "2", "3", "4", "6", "8"]);
const SPACING_UTILITY = /^-?(p(?:bs|be|[xytrblse])?|m(?:bs|be|[xytrblse])?|gap(?:-[xy])?|space-[xy])-(.+)$/u;
/** Values Tailwind reads as a length; anything else (`my-mac`) is not a class. */
const LENGTH_VALUE = /^(?:\d+(?:\.\d+)?|px|\[.*\]|\(.*\))$/u;

const MESSAGE = (classes: string[]) =>
  `Spacing off the scale (ui-guidelines 2.4): ${classes.join(", ")}. Use 0.5, 1, 1.5, 2, 3, 4, 6 or 8 (2–32 px).`;

/** The spacing classes in a class string that are off the scale. */
export function offScale(text: string): string[] {
  const found: string[] = [];
  for (const { token, utility } of classUtilities(text)) {
    const match = SPACING_UTILITY.exec(utility);
    if (!match) continue;
    const [, kind = "", value = ""] = match;
    if (value === "auto" && kind.startsWith("m")) continue;
    if (value === "reverse" && kind.startsWith("space")) continue;
    if (!LENGTH_VALUE.test(value) || SCALE.has(value)) continue;
    found.push(token);
  }
  return found;
}

export default defineRule({
  meta: {
    type: "problem",
    docs: { description: "Keep padding, margin and gaps on the ui-guidelines 2.4 scale." },
  },
  create(context) {
    const check = (node: ESTree.Node) => {
      const text = stringOf(node);
      if (text === undefined) return;
      const bad = offScale(text);
      if (bad.length) context.report({ node, message: MESSAGE(bad) });
    };
    return { Literal: check, TemplateLiteral: check };
  },
});
