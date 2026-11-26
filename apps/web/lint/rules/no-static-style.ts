import { defineRule, type ESTree } from "@oxlint/plugins";

// A style={{ ... }} whose values are all written in the source is a
// design value that bypassed the tokens. Inline style is only for values
// computed at run time (a progress width, a measured height).
function isStaticValue(node: ESTree.Node): boolean {
  switch (node.type) {
    case "Literal":
      return true;
    case "TemplateLiteral":
      return node.expressions.length === 0;
    case "UnaryExpression":
      return node.argument.type === "Literal";
    default:
      return false;
  }
}

export default defineRule({
  meta: {
    type: "problem",
    docs: {
      description: "Disallow style={{ ... }} with only literal values; use token utilities.",
    },
  },
  create(context) {
    return {
      JSXAttribute(node) {
        if (node.name.type !== "JSXIdentifier" || node.name.name !== "style") return;
        const value = node.value;
        if (!value || value.type !== "JSXExpressionContainer") return;
        const expression = value.expression;
        if (expression.type !== "ObjectExpression") return;
        const allStatic = expression.properties.every(
          (property) =>
            property.type === "Property" && !property.computed && isStaticValue(property.value),
        );
        if (!allStatic) return;
        context.report({
          node,
          message:
            "Static inline style: use token utilities (bg-surface, p-4, rounded-lg) or a primitive's variant. style={} is only for values computed at run time (docs/web-ui.md).",
        });
      },
    };
  },
});
