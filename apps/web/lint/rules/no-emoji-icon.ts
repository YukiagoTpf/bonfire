import { defineRule, type ESTree } from "@oxlint/plugins";

// Characters that may fall back to a colour emoji font (ui-guidelines 1.10):
// pictographs, and the dingbat and symbol blocks (✳ ✔ ✓ ⚠ ★). Arrows such
// as → and › are fine.
const EMOJI_LIKE = /[\p{Extended_Pictographic}\u{2600}-\u{27BF}]/u;

const MESSAGE =
  "Do not draw icons with emoji or dingbat characters (ui-guidelines 1.10): they turn into colour emoji where the font lacks them. Use an icon from @/ui/icons.";

function isJsxChildExpression(node: ESTree.Node): boolean {
  const container = (node as { parent?: ESTree.Node }).parent;
  if (!container || container.type !== "JSXExpressionContainer") return false;
  const owner = (container as { parent?: ESTree.Node }).parent;
  return owner?.type === "JSXElement" || owner?.type === "JSXFragment";
}

export default defineRule({
  meta: {
    type: "problem",
    docs: {
      description: "Disallow emoji and dingbat characters written as JSX text.",
    },
  },
  create(context) {
    return {
      JSXText(node) {
        if (EMOJI_LIKE.test(node.value)) context.report({ node, message: MESSAGE });
      },
      Literal(node) {
        if (typeof node.value !== "string" || !EMOJI_LIKE.test(node.value)) return;
        if (isJsxChildExpression(node)) context.report({ node, message: MESSAGE });
      },
      TemplateLiteral(node) {
        if (!isJsxChildExpression(node)) return;
        if (node.quasis.some((quasi) => EMOJI_LIKE.test(quasi.value.cooked ?? ""))) {
          context.report({ node, message: MESSAGE });
        }
      },
    };
  },
});
