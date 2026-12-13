import { createRequire } from "node:module";

export function productionFile(file) {
  return /\.(?:[cm]?[jt]sx?|swift)$/.test(file) &&
    !/(?:^|\/)(?:dev|__tests__|tests?|__fixtures__|fixtures?|demos?|gallery|node_modules)\//i.test(file) &&
    !/(?:^|[/.])(?:test|spec|demo|stories|fixtures?|d|pb)\.[^.]+$/i.test(file) &&
    !file.startsWith("apps/web/src/protocol/") &&
    !/\/DemoH?(?:\+[^/]+)?\.swift$/.test(file);
}

const visibleName = /^(?:title|label|children|placeholder|alt|aria-label|ariaLabel|description|detail|message|body|tooltip|text|buttons|.*Label|.*Title)$/;
const buttonName = /(?:[Bb]utton|MenuItem)$|^(?:confirm|cancel|submit|action)(?:Label|Text|Title)?$/;

function collector(source, names) {
  const rows = [];
  function add(value, start, visible, button) {
    const text = value.trim().replace(/\s+/g, " ");
    if (!text || !(visible || button || names?.has(text) || /\p{Script=Han}/u.test(text))) return;
    const line = source.slice(0, start).split("\n").length;
    rows.push({ text, line, button });
  }
  return { rows, add };
}

// Load Vite from the web workspace only when scanning JS. The iOS preflight
// must work without node_modules, Xcode, or a generated project.
const webRequire = createRequire(new URL("../../apps/web/package.json", import.meta.url));

export function extractJS(file, source, names) {
  const { parseSync } = webRequire("vite");
  const { decodeHTMLStrict } = webRequire("entities");
  const { errors, program } = parseSync(file, source);
  if (errors.length) throw new Error(file + ": " + errors[0].message);
  const { rows, add } = collector(source, names);

  function visit(node, visible = false, button = false) {
    if (!node || typeof node !== "object") return;
    if (Array.isArray(node)) {
      for (const child of node) visit(child, visible, button);
      return;
    }
    if (node.type?.startsWith("TS")) {
      if (node.expression) visit(node.expression, visible, button);
      return;
    }
    switch (node.type) {
      case "IfStatement":
        if (node.test.name === "BONFIRE_GALLERY") {
          visit(node.alternate);
          return;
        }
        break;
      case "JSXElement": {
        const { name, attributes } = node.openingElement;
        const action = button || buttonName.test(name.name?.name ?? name.name) ||
          attributes.some(attr => attr.name?.name === "role" && attr.value?.value === "button");
        visit(attributes, false, action);
        visit(node.children, true, action);
        return;
      }
      case "JSXAttribute":
      case "Property": {
        const name = node.name?.name ?? node.key?.name ?? node.key?.value ?? "";
        if (/^(?:className|style|id|key|role|data-.*|testID)$/.test(name)) return;
        const action = buttonName.test(name) || name === "buttons" ||
          (button && /^(?:label|aria-label|ariaLabel|title|children)$/.test(name));
        if (node.type === "JSXAttribute" && node.value?.type === "Literal") {
          add(decodeHTMLStrict(node.value.value), node.value.start, visibleName.test(name), action);
        } else visit(node.value, visibleName.test(name), action);
        return;
      }
      case "JSXText":
        add(decodeHTMLStrict(node.value), node.start, true, button);
        return;
      case "Literal":
        if (typeof node.value === "string") add(node.value, node.start, visible, button);
        return;
      case "TemplateLiteral":
        add(node.quasis.map(q => q.value.cooked ?? q.value.raw).join("{}"), node.start, visible, button);
        visit(node.expressions, visible, false);
        return;
      case "CallExpression":
        if (node.callee.object?.name === "console") return;
        break;
      case "ConditionalExpression":
        visit(node.test);
        visit(node.consequent, visible, button);
        visit(node.alternate, visible, button);
        return;
      case "BinaryExpression":
        if (node.operator !== "+") return;
        break;
      case "VariableDeclarator":
        visit(node.init, visibleName.test(node.id.name), buttonName.test(node.id.name));
        return;
      case "SwitchCase":
        visit(node.consequent);
        return;
      case "ImportDeclaration":
        return;
    }
    for (const child of Object.values(node)) visit(child, visible, button);
  }
  visit(program);
  return rows;
}

// Drop demo branches without shifting diagnostic lines. Keep both sides of
// other build conditions since either can contain production copy.
function releaseSource(source) {
  const stack = [];
  return source.split("\n").map(line => {
    if (/^\s*#if\b/.test(line)) stack.push(/^\s*#if DEBUG\s*(?:\/\/.*)?$/.test(line));
    else if (/^\s*#(?:else|elseif)\b/.test(line)) stack[stack.length - 1] = false;
    else if (/^\s*#endif\b/.test(line)) stack.pop();
    return stack.includes(true) ? "" : line;
  }).join("\n");
}

// Swift strings can contain expressions with comments, balanced calls and
// more strings. Scan the expression separately and use {} in the outer text.
export function extractSwift(source, names) {
  source = releaseSource(source);
  const { rows, add } = collector(source, names);
  walkSwift(source, (value, start) => {
    const before = source.slice(Math.max(0, start - 160), start);
    const call = before.match(/(\w+)\s*[(:]\s*$/)?.[1] ?? "";
    if (/^(?:print|debugPrint|NSLog|assert|fatalError|precondition|debug|trace)$/.test(call)) return;
    const visible = /^(?:Text|Label|Button|TextField|SecureField|Toggle|Menu|navigationTitle|accessibilityLabel|alert|help|Section|LabeledContent)$/.test(call);
    const button = buttonName.test(call) ||
      /(?:Button\s*(?:\([^{}]*\))?|label:)\s*\{\s*(?:Text|Label)\(\s*$/.test(before);
    add(value, start, visible || visibleName.test(call), button);
  });
  return rows;
}

// Share the Swift lexer with the parity gate, which also checks debug code.
export function walkSwift(source, onString, onComment) {
  let i = 0;

  function blockComment() {
    let depth = 1;
    i += 2;
    while (i < source.length) {
      if (source.startsWith("/*", i)) { depth++; i += 2; }
      else if (source.startsWith("*/", i)) {
        i += 2;
        if (--depth === 0) return;
      } else i++;
    }
    throw new Error("Unterminated Swift comment");
  }

  function literal(start, hashes) {
    const quote = source.startsWith('"""', i) ? '"""' : '"';
    const close = quote + hashes;
    const escape = "\\" + hashes;
    i += quote.length;
    let value = "";
    while (i < source.length) {
      if (source.startsWith(close, i)) {
        i += close.length;
        onString(value, start, i);
        return;
      }
      if (!source.startsWith(escape, i)) { value += source[i++]; continue; }
      i += escape.length;
      const char = source[i++];
      if (char === "(") {
        code(true);
        value += "{}";
      } else if (char === "u" && source[i] === "{") {
        const end = source.indexOf("}", i);
        if (end < 0) throw new Error("Unterminated Swift escape");
        value += String.fromCodePoint(parseInt(source.slice(i + 1, end), 16));
        i = end + 1;
      } else {
        value += ({ n: "\n", t: "\t", r: "\r", "\n": "" })[char] ?? char;
      }
    }
    throw new Error("Unterminated Swift string");
  }

  function code(interpolated) {
    let depth = 1;
    while (i < source.length) {
      if (source.startsWith("//", i)) {
        const start = i;
        const end = source.indexOf("\n", i);
        i = end < 0 ? source.length : end + 1;
        onComment?.(start, i);
      } else if (source.startsWith("/*", i)) {
        const start = i;
        blockComment();
        onComment?.(start, i);
      } else if (source[i] === '"' || source[i] === "#") {
        const start = i;
        while (source[i] === "#") i++;
        if (source[i] === '"') literal(start, source.slice(start, i));
      } else {
        const char = source[i++];
        if (interpolated && char === "(") depth++;
        if (interpolated && char === ")" && --depth === 0) return;
      }
    }
    if (interpolated) throw new Error("Unterminated Swift interpolation");
  }

  code(false);
}
