import { defineRule, type ESTree } from "@oxlint/plugins";

import { classUtilities, splitOutsideBrackets, stringOf } from "./class-utilities.ts";
import { isTextSize } from "./type-scale.ts";

const DISABLED = /^(?:disabled|aria-disabled|aria-\[disabled=true\]|data-disabled|data-\[disabled\]|has-\[input:disabled\])$/u;
const FADE_STATE = /^(?:starting|data-\[(?:starting|ending)-style\])$/u;
const OPACITY = /^(?:opacity-(?:\d+(?:\.\d+)?|\[.+\]|\(.+\))|\[opacity:.+\])$/u;
const MESSAGE = "Choose a text tier such as text-secondary or text-tertiary instead of dimming text with opacity (docs/design-system.md §3.3).";

export default defineRule({
  meta: { type: "problem", docs: { description: MESSAGE } },
  create(context) {
    const check = (node: ESTree.Node) => {
      const text = stringOf(node);
      if (text === undefined) return;
      const bad = classUtilities(text).filter(({ utility, variants }) => {
        if (variants.some((variant) => DISABLED.test(variant))) return false;
        if (OPACITY.test(utility)) {
          // Zero and full opacity toggle visibility without creating a text tier.
          return utility !== "opacity-0" && utility !== "opacity-100"
            && !variants.some((variant) => FADE_STATE.test(variant));
        }
        if (!utility.startsWith("text-")) return false;
        const [base = "", modifier] = splitOutsideBrackets(utility, "/");
        return modifier !== undefined && !isTextSize(base);
      }).map(({ token }) => token);
      if (bad.length) context.report({ node, message: `${MESSAGE} Found: ${bad.join(", ")}.` });
    };
    return { Literal: check, TemplateLiteral: check };
  },
});
