import { defineRule, type ESTree } from "@oxlint/plugins";

// Motion is feedback only: appear, disappear, move (ui-guidelines 9.1).
// Looping utilities (animate-*) and `infinite` in a style are decoration;
// the Spinner primitive is the one exception and is exempted in
// .oxlintrc.json.
const ANIMATE_UTILITY = /(?:^|[\s:])animate-(?!none\b)[\w-]+/u;
const ANIMATION_KEYS = new Set(["animation", "animationIterationCount"]);

const MESSAGE =
  "Decorative looping animation (ui-guidelines 9.1): motion only shows something appearing, leaving or moving. For work in progress use <Spinner/>.";

function stringOf(node: ESTree.Node): string | undefined {
  if (node.type === "Literal" && typeof node.value === "string") return node.value;
  if (node.type === "TemplateLiteral") return node.quasis.map((q) => q.value.cooked ?? "").join(" ");
  return undefined;
}

export default defineRule({
  meta: {
    type: "problem",
    docs: { description: "Disallow looping animations outside the Spinner primitive." },
  },
  create(context) {
    const check = (node: ESTree.Node) => {
      const text = stringOf(node);
      if (text !== undefined && ANIMATE_UTILITY.test(text)) context.report({ node, message: MESSAGE });
    };
    return {
      Literal: check,
      TemplateLiteral: check,
      Property(node) {
        if (node.key.type !== "Identifier" || !ANIMATION_KEYS.has(node.key.name)) return;
        const text = stringOf(node.value);
        if (text?.includes("infinite")) context.report({ node, message: MESSAGE });
      },
    };
  },
});
