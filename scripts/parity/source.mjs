import { existsSync, readdirSync, readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { basename, join, posix } from "node:path";
import { walkSwift } from "../copy/strings.mjs";

const webRequire = createRequire(new URL("../../apps/web/package.json", import.meta.url));
const web = "apps/web/src";
const apple = "apps/apple";
const barrel = web + "/ui/icons.tsx";

function sources(root, dir, pattern) {
  if (!existsSync(join(root, dir))) return [];
  return readdirSync(join(root, dir), { recursive: true }).sort()
    .map(file => dir + "/" + file.replaceAll("\\", "/")).filter(file => pattern.test(file));
}

function visit(node, fn) {
  if (!node || typeof node !== "object") return;
  if (Array.isArray(node)) {
    for (const child of node) visit(child, fn);
    return;
  }
  if (typeof node.type === "string") fn(node);
  for (const child of Object.values(node)) visit(child, fn);
}

function literal(node) {
  if (node?.type === "Literal" && typeof node.value === "string") return node.value;
  if (node?.type === "TemplateLiteral" && !node.expressions.length) return node.quasis[0].value.cooked;
}

// Vite records public value exports separately from type exports. Resolve
// simple local wrappers (the filled Square) against their actual JSX glyph.
function iconExports({ module, program }) {
  const locals = new Map();
  for (const imp of module.staticImports) {
    if (imp.moduleRequest.value !== "lucide-react") continue;
    for (const entry of imp.entries) {
      if (!entry.isType) locals.set(entry.localName.value, entry.importName.name);
    }
  }
  visit(program, node => {
    if (node.type !== "VariableDeclarator") return;
    const glyphs = new Set();
    visit(node.init, child => {
      if (child.type === "JSXOpeningElement" && locals.has(child.name.name)) glyphs.add(locals.get(child.name.name));
    });
    if (glyphs.size === 1) locals.set(node.id.name, [...glyphs][0]);
    else if (locals.has(node.init?.name)) locals.set(node.id.name, locals.get(node.init.name));
  });

  const exports = new Map();
  for (const decl of module.staticExports) {
    for (const entry of decl.entries) {
      if (entry.isType) continue;
      const name = entry.exportName.name;
      if (!name || exports.has(name)) throw new Error(barrel + ": expected unique named icon exports");
      const glyph = entry.moduleRequest?.value === "lucide-react" ? entry.importName.name : locals.get(entry.localName.name);
      exports.set(name, glyph);
    }
  }
  return exports;
}

export function scanWeb(root, errors) {
  const { parseSync } = webRequire("vite");
  const files = sources(root, web, /\.[cm]?[jt]sx?$/);
  const tests = new Set();
  const components = [];
  let exports;
  for (const file of files) {
    const test = /(?:\.(?:test|spec)\.[^/]+$|\/(?:__tests__|tests?)\/)/.test(file);
    if (!test && file.startsWith(web + "/ui/agent/") && file !== web + "/ui/agent/index.ts") components.push(file);
    const source = readFileSync(join(root, file), "utf8");
    if (file !== barrel && !test && !/lucide|\\[xu]/i.test(source)) continue;
    const parsed = parseSync(file, source);
    if (parsed.errors.length) throw new Error(file + ": " + parsed.errors[0].message);
    if (file === barrel) {
      exports = iconExports(parsed);
      continue;
    }
    visit(parsed.program, node => {
      if (test && literal(node)) tests.add(literal(node));
      let specifier;
      if (node.type === "CallExpression" && node.callee.name === "require") specifier = node.arguments[0];
      else if (node.type === "TSExternalModuleReference") specifier = node.expression;
      else if (node.type.startsWith("Import") || node.type.startsWith("Export")) specifier = node.source;
      if (/^lucide-react(?:\/|$)/.test(literal(specifier))) {
        const line = source.slice(0, node.start).split("\n").length;
        errors.push(file + ":" + line + " import icons from ui/icons.tsx instead of lucide-react");
      }
    });
  }
  if (!exports) throw new Error("Missing " + barrel);
  return { exports, components, tests };
}

// The same lexer as copy-check handles nested block comments, raw strings,
// interpolation and escapes. Only literal arguments (including ternary
// branches) are checked, not arbitrary strings returned by helper functions.
export function swiftSource(source) {
  const strings = [];
  const comments = [];
  walkSwift(source, (text, start, end) => strings.push({ text, start, end }),
    (start, end) => comments.push([start, end]));
  const parts = [];
  let offset = 0;
  for (const [start, end] of comments) {
    parts.push(source.slice(offset, start), " ".repeat(end - start));
    offset = end;
  }
  const code = parts.join("") + source.slice(offset);
  const starts = new Map(strings.map(s => [s.end, s.start]));
  // Stop at the enclosing call or the previous argument. An unrelated
  // ternary in a subsequent modifier is not part of the symbol expression.
  function symbolArgument(start) {
    let i = start;
    while (i && /\s/.test(code[i - 1])) i--;
    if (!/[?:]/.test(code[i - 1])) return false;
    let depth = 0;
    while (i > 0) {
      if (starts.has(i)) {
        i = starts.get(i);
        continue;
      }
      const ch = code[i - 1];
      if (!depth && "(,;{}".includes(ch)) break;
      if (ch === ")") depth++;
      if (ch === "(") depth--;
      i--;
    }
    return /^\s*system(?:Image|Name)\s*:/.test(code.slice(i, start));
  }
  const symbols = [];
  const resources = [];
  for (const { text, start, end } of strings) {
    if (!text || text.includes("{}")) continue;
    if (symbolArgument(start)) {
      symbols.push({ sf: text.trim(), line: source.slice(0, start).split("\n").length });
    }
    if (/^\s*,\s*withExtension\s*:\s*"json"/.test(code.slice(end)) && /\bforResource\s*:\s*$/.test(code.slice(0, start))) {
      resources.push(text + ".json");
    }
  }
  return { symbols, resources, strings: strings.map(s => s.text) };
}

export function scanSwift(root, registered) {
  const hits = [];
  const components = [];
  const tests = new Set();
  const resources = new Set();
  for (const dir of ["Bonfire", "Shared", "Widgets", "Notify", "BonfireTests", "BonfireUITests"]) {
    const test = dir.endsWith("Tests");
    for (const file of sources(root, apple + "/" + dir, /\.swift$/)) {
      if (/\/Bonfire\/UI\/Agent(?:\/|Components\.swift$)/.test(file)) components.push(file);
      const source = readFileSync(join(root, file), "utf8");
      if (!test && !/system(?:Image|Name)/.test(source)) continue;
      const { symbols, strings, resources: bundled } = swiftSource(source);
      if (test) {
        for (const s of strings) tests.add(s);
        for (const name of bundled) resources.add(name);
      }
      for (const { sf, line } of symbols) {
        if (!registered.has(sf)) hits.push({ file, sf, line });
      }
    }
  }
  // XcodeGen flattens test resources. Match the exact source path in the
  // test target as well as the resource name in an actual Swift test.
  const project = join(root, apple, "project.yml");
  if (resources.size && existsSync(project)) {
    const yaml = readFileSync(project, "utf8");
    const targets = yaml.match(/^  \w+Tests:\s*\n(?:^ {4,}.*\n|^\s*\n)*/gm) ?? [];
    for (const target of targets) {
      for (const match of target.matchAll(/^\s*-\s*path:\s*["']?([^\s"']+\.json)["']?\s*\n\s*buildPhase:\s*resources\b/gm)) {
        const path = posix.join(apple, match[1]);
        if (resources.has(basename(path))) tests.add(path);
      }
    }
  }
  return { hits, components, tests };
}
