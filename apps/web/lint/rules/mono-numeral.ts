import { defineRule, type ESTree } from "@oxlint/plugins";

import { classUtilities, jsxAttribute, localConstant, MAX_EXPRESSION_DEPTH, stringOf } from "./class-utilities.ts";

const CLASS_HELPERS = new Set(["cn", "clsx", "twMerge"]);
const MESSAGE = "Use tabular-nums with the UI font for numbers, or font-mono for code, paths and IDs (docs/design-system.md §3.4).";

type NumeralClasses = { mono: boolean; tabular: boolean; both: boolean };
const EMPTY: NumeralClasses = { mono: false, tabular: false, both: false };

function inString(text: string): NumeralClasses {
  const utilities = classUtilities(text);
  const mono = utilities.some(({ utility }) => utility === "font-mono");
  const tabular = utilities.some(({ utility }) => utility === "tabular-nums");
  return { mono, tabular, both: mono && tabular };
}

function join(left: NumeralClasses, right: NumeralClasses): NumeralClasses {
  return {
    mono: left.mono || right.mono,
    tabular: left.tabular || right.tabular,
    both: left.both || right.both || (left.mono && right.tabular) || (left.tabular && right.mono),
  };
}

function either(left: NumeralClasses, right: NumeralClasses): NumeralClasses {
  return { mono: left.mono || right.mono, tabular: left.tabular || right.tabular, both: left.both || right.both };
}

export default defineRule({
  meta: { type: "problem", docs: { description: MESSAGE } },
  create(context) {
    const reported = new WeakSet<ESTree.Node>();

    function check(node: ESTree.Node, classes: NumeralClasses): NumeralClasses {
      if (!classes.both) return classes;
      if (!reported.has(node)) {
        context.report({ node, message: MESSAGE });
        reported.add(node);
      }
      // The inner expression already identifies the conflicting pair.
      return EMPTY;
    }

    function classesOf(node: ESTree.Node, depth = 0): NumeralClasses {
      if (depth >= MAX_EXPRESSION_DEPTH) return EMPTY;
      const read = (child: ESTree.Node) => classesOf(child, depth + 1);
      switch (node.type) {
        case "Literal":
          return check(node, inString(stringOf(node) ?? ""));
        case "TemplateLiteral":
          return check(node, node.expressions.map(read).reduce(join, inString(stringOf(node) ?? "")));
        case "CallExpression":
          if (node.callee.type !== "Identifier" || !CLASS_HELPERS.has(node.callee.name)) return EMPTY;
          return check(node, node.arguments.map(read).reduce(join, EMPTY));
        case "ArrayExpression":
          return check(node, node.elements.map((item) => item ? read(item) : EMPTY).reduce(join, EMPTY));
        case "ConditionalExpression":
          return either(read(node.consequent), read(node.alternate));
        case "LogicalExpression":
          return node.operator === "&&" ? read(node.right) : either(read(node.left), read(node.right));
        case "Identifier": {
          const value = localConstant(node, context.sourceCode);
          return value ? read(value) : EMPTY;
        }
        case "BinaryExpression":
          return node.operator === "+" ? check(node, join(read(node.left), read(node.right))) : EMPTY;
        case "TSAsExpression":
        case "TSSatisfiesExpression":
          return read(node.expression);
        default:
          return EMPTY;
      }
    }

    return {
      Literal: (node) => { classesOf(node); },
      TemplateLiteral: (node) => { classesOf(node); },
      JSXAttribute(node) {
        if (jsxAttribute(node, "className") && node.value?.type === "JSXExpressionContainer") {
          classesOf(node.value.expression);
        }
      },
    };
  },
});
