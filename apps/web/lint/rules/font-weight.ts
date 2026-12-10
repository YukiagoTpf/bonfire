import { defineRule, type ESTree } from "@oxlint/plugins";

import { classUtilities, hasInlineStyle, jsxAttribute, stringOf } from "./class-utilities.ts";

// Only the owned prose elements in Markdown may use 600 without a 17 px title.
const MARKDOWN = /(?:^|[/\\])src[/\\]ui[/\\]Markdown\.tsx$/u;
const PROSE_HEADING = /^(?:h[1-6]|th)$/u;
const OTHER_WEIGHT = /^font-(?:thin|extralight|light|bold|extrabold|black|\d+)$/u;
const ARBITRARY_WEIGHT = /^font-(?:[[(])(?!family-name:|generic-name:|sans-serif[\])]|serif[\])]|monospace[\])])/u;
const WEIGHT_PROPERTIES = new Set(["fontWeight", "font-weight"]);
const MESSAGE = "Use font-normal or font-medium. Reserve font-semibold for allowlisted titles or prose headings and table headers (docs/design-system.md §3.2).";

export default defineRule({
  meta: { type: "problem", docs: { description: MESSAGE } },
  create(context) {
    function allowSemibold(node: ESTree.Node): boolean {
      if (!MARKDOWN.test(context.filename)) return false;
      let parent = node.parent;
      while (parent && parent.type !== "JSXAttribute" && parent.type !== "JSXElement") parent = parent.parent;
      if (parent?.type !== "JSXAttribute" || !jsxAttribute(parent, "className")) return false;
      const element = parent.parent;
      return element.type === "JSXOpeningElement" && element.name.type === "JSXIdentifier"
        && PROSE_HEADING.test(element.name.name);
    }
    const check = (node: ESTree.Node) => {
      const text = stringOf(node);
      if (text === undefined) return;
      const bad = classUtilities(text).filter(({ utility }) => {
        if (utility === "font-semibold") return !allowSemibold(node);
        return OTHER_WEIGHT.test(utility) || ARBITRARY_WEIGHT.test(utility) || utility.startsWith("[font-weight:");
      }).map(({ token }) => token);
      if (bad.length) context.report({ node, message: `${MESSAGE} Found: ${bad.join(", ")}.` });
    };
    return {
      Literal: check,
      TemplateLiteral: check,
      JSXAttribute(node) {
        if (hasInlineStyle(node, WEIGHT_PROPERTIES, context.sourceCode) || jsxAttribute(node, "fontWeight")) {
          context.report({ node, message: MESSAGE });
        }
      },
    };
  },
});
