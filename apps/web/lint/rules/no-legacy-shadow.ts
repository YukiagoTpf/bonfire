import { defineRule, type ESTree } from "@oxlint/plugins";

// Elevation names are the four roles in docs/web-ui.md 3.2. Tailwind's
// leftover sm/md/lg aliases are gone; pages must say which surface it is.
const LEGACY = /^(shadow-(?:sm|md|lg))$/u;
const MESSAGE =
  "Legacy shadow: use shadow-xs, shadow-card, shadow-popover or shadow-dialog (docs/web-ui.md 3.2).";

function stringOf(node: ESTree.Node): string | undefined {
  if (node.type === "Literal" && typeof node.value === "string") return node.value;
  if (node.type === "TemplateLiteral") return node.quasis.map((q) => q.value.cooked ?? "").join(" ");
  return undefined;
}

function utilityOf(token: string): string {
  let depth = 0;
  let start = 0;
  for (let i = 0; i < token.length; i++) {
    const c = token[i];
    if (c === "[" || c === "(") depth++;
    else if (c === "]" || c === ")") depth--;
    else if (c === ":" && depth === 0) start = i + 1;
  }
  return token.slice(start).replace(/^!|!$/gu, "");
}

export function legacyShadows(text: string): string[] {
  const found: string[] = [];
  for (const token of text.split(/\s+/u)) {
    if (!token) continue;
    if (LEGACY.test(utilityOf(token))) found.push(token);
  }
  return found;
}

export default defineRule({
  meta: {
    type: "problem",
    docs: { description: "Disallow shadow-sm, shadow-md and shadow-lg; use the named elevation tokens." },
  },
  create(context) {
    const check = (node: ESTree.Node) => {
      const text = stringOf(node);
      if (text === undefined) return;
      const bad = legacyShadows(text);
      if (bad.length) context.report({ node, message: `${MESSAGE} Found: ${bad.join(", ")}.` });
    };
    return { Literal: check, TemplateLiteral: check };
  },
});
