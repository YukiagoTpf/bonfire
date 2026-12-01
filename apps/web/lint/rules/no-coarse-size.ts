import { defineRule, type ESTree } from "@oxlint/plugins";

// Type and control sizes follow the pointer through tokens (docs/web-ui.md 3.1).
// Pages must not override h-/min-h-/size-/w-/text- under pointer-coarse:.
// Hit-area pseudos (after:, before:, opacity, flex) stay allowed.
const COARSE_SIZE = /(?:^|:)pointer-coarse:(?:h-|min-h-|size-|w-|text-)/u;
const MESSAGE =
  "Sizes follow the pointer through tokens, docs/web-ui.md 3.1. Do not write pointer-coarse: h-/min-h-/size-/w-/text- outside src/ui/.";

function stringOf(node: ESTree.Node): string | undefined {
  if (node.type === "Literal" && typeof node.value === "string") return node.value;
  if (node.type === "TemplateLiteral") return node.quasis.map((q) => q.value.cooked ?? "").join(" ");
  return undefined;
}

function isUiSource(filename: string): boolean {
  return filename.replaceAll("\\", "/").includes("/src/ui/");
}

export function coarseSizeClasses(text: string): string[] {
  const found: string[] = [];
  for (const token of text.split(/\s+/u)) {
    if (token && COARSE_SIZE.test(token)) found.push(token);
  }
  return found;
}

export default defineRule({
  meta: {
    type: "problem",
    docs: {
      description: "Disallow pointer-coarse size/type overrides outside src/ui/; tokens already switch with the pointer.",
    },
  },
  create(context) {
    if (isUiSource(context.filename)) return {};
    const check = (node: ESTree.Node) => {
      const text = stringOf(node);
      if (text === undefined) return;
      const bad = coarseSizeClasses(text);
      if (bad.length) context.report({ node, message: `${MESSAGE} Found: ${bad.join(", ")}.` });
    };
    return { Literal: check, TemplateLiteral: check };
  },
});
