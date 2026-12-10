import type { ESTree, SourceCode } from "@oxlint/plugins";

// Bound recursion when following local constants and composed expressions.
export const MAX_EXPRESSION_DEPTH = 12;

export function stringOf(node: ESTree.Node): string | undefined {
  if (node.type === "Literal" && typeof node.value === "string") return node.value;
  if (node.type === "TemplateLiteral") return node.quasis.map((q) => q.value.cooked ?? "").join(" ");
  return undefined;
}

/** Split a Tailwind candidate outside arbitrary selectors and values. */
export function splitOutsideBrackets(token: string, delimiter: string): string[] {
  const parts: string[] = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < token.length; i++) {
    const c = token[i];
    if (c === "\\") i++;
    else if (c === "[" || c === "(") depth++;
    else if (c === "]" || c === ")") depth--;
    else if (c === delimiter && depth === 0) {
      parts.push(token.slice(start, i));
      start = i + 1;
    }
  }
  parts.push(token.slice(start));
  return parts;
}

export function classUtilities(text: string) {
  return text.trim().split(/\s+/u).map((token) => {
    const variants = splitOutsideBrackets(token, ":");
    const utility = (variants.pop() ?? "").replace(/^!|!$/gu, "");
    return { token, utility, variants };
  });
}

export function jsxAttribute(node: ESTree.JSXAttribute, name: string): boolean {
  return node.name.type === "JSXIdentifier" && node.name.name === name;
}

export function localConstant(node: Extract<ESTree.Node, { type: "Identifier" }>, sourceCode: SourceCode) {
  let scope = sourceCode.getScope(node);
  while (!scope.set.has(node.name) && scope.upper) scope = scope.upper;
  const definition = scope.set.get(node.name)?.defs[0];
  if (definition?.parent?.type !== "VariableDeclaration" || definition.parent.kind !== "const") return undefined;
  const declaration = definition.node;
  if (declaration.type !== "VariableDeclarator" || declaration.id.type !== "Identifier") return undefined;
  return declaration.init ?? undefined;
}

/** Find inline style keys in objects, conditional branches and local constants. */
export function hasInlineStyle(node: ESTree.JSXAttribute, names: ReadonlySet<string>, sourceCode: SourceCode): boolean {
  if (!jsxAttribute(node, "style") || node.value?.type !== "JSXExpressionContainer") return false;
  function includes(node: ESTree.Node, depth = 0): boolean {
    if (depth >= MAX_EXPRESSION_DEPTH) return false;
    const read = (child: ESTree.Node) => includes(child, depth + 1);
    switch (node.type) {
      case "ObjectExpression":
        return node.properties.some((property) => {
          if (property.type === "SpreadElement") return read(property.argument);
          const { key } = property;
          if (!property.computed && key.type === "Identifier") return names.has(key.name);
          return key.type === "Literal" && typeof key.value === "string" && names.has(key.value);
        });
      case "ConditionalExpression":
        return read(node.consequent) || read(node.alternate);
      case "LogicalExpression":
        return read(node.left) || read(node.right);
      case "Identifier": {
        const value = localConstant(node, sourceCode);
        return value !== undefined && read(value);
      }
      case "TSAsExpression":
      case "TSSatisfiesExpression":
        return read(node.expression);
      default:
        return false;
    }
  }
  return includes(node.value.expression);
}
