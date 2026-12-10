import { defineRule, type ESTree } from "@oxlint/plugins";

import { classUtilities, hasInlineStyle, jsxAttribute, splitOutsideBrackets, stringOf } from "./class-utilities.ts";

const TYPE_SCALE = new Set(["text-2xs", "text-xs", "text-sm", "text-base", "text-md", "text-lg", "text-xl", "text-2xl", "text-3xl"]);

const SIZE_KEYWORD = /^(?:(?:xx?-)?(?:small|large)|x{3}-large|medium|smaller|larger)$/u;
const ARBITRARY_SIZE = /^(?:size:|length:|percentage:|absolute-size:|relative-size:|(?:calc|min|max|clamp)\(|-?(?:\d|\.\d))/u;
const OTHER_SIZE_TIER = /^text-(?:\d+(?:\.\d+)?|\d+xl|\d+xs|xxs|xxl)$/u;
const SIZE_PROPERTIES = new Set(["fontSize", "font-size", "font"]);
const MESSAGE = "Use the text-2xs through text-3xl size tiers (minimum 11 px) instead of custom font sizes (docs/design-system.md §3.1).";

function isCustomSize(base: string): boolean {
  if (/^\[font(?:-size)?:/u.test(base) || OTHER_SIZE_TIER.test(base)) return true;
  const value = /^text-(?:\[(.+)\]|\((.+)\))$/u.exec(base);
  if (!value) return false;
  const arbitrary = value[1] ?? value[2] ?? "";
  return ARBITRARY_SIZE.test(arbitrary) || SIZE_KEYWORD.test(arbitrary);
}

export function isTextSize(base: string): boolean {
  return TYPE_SCALE.has(base) || isCustomSize(base);
}

export default defineRule({
  meta: { type: "problem", docs: { description: MESSAGE } },
  create(context) {
    const check = (node: ESTree.Node) => {
      const text = stringOf(node);
      if (text === undefined) return;
      const bad = classUtilities(text).filter(({ utility }) => {
        const [base = ""] = splitOutsideBrackets(utility, "/");
        return !TYPE_SCALE.has(base) && isCustomSize(base);
      }).map(({ token }) => token);
      if (bad.length) context.report({ node, message: `${MESSAGE} Found: ${bad.join(", ")}.` });
    };
    return {
      Literal: check,
      TemplateLiteral: check,
      JSXAttribute(node) {
        if (hasInlineStyle(node, SIZE_PROPERTIES, context.sourceCode) || jsxAttribute(node, "fontSize")) {
          context.report({ node, message: MESSAGE });
        }
      },
    };
  },
});
