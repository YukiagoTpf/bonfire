import { existsSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { generateAgentLogos, SOURCE as AGENT_LOGOS } from "./generate-agent-logos.mjs";
import { generateIcons } from "./generate-icons-doc.mjs";
import { generateComponents } from "./generate-components-doc.mjs";
import { loadRegistry, swiftIcons } from "./parity/registry.mjs";
import { scanSwift, scanWeb } from "./parity/source.mjs";

function checkIcons(icons, exports, errors) {
  const names = new Map();
  for (const row of icons) {
    if (!row.react) continue;
    for (const name of [row.react, ...row.aliases ?? []]) {
      if (names.has(name)) errors.push("Duplicate React icon: " + name);
      names.set(name, row);
      if (!exports.has(name)) errors.push("Missing export in ui/icons.tsx: " + name);
      else if (exports.get(name) !== row.lucide) errors.push(name + " must use " + row.lucide + " in ui/icons.tsx");
    }
  }
  for (const name of exports.keys()) {
    if (!names.has(name)) errors.push("Unregistered ui/icons.tsx export: " + name);
  }
  for (const key of ["sf", "lucide"]) {
    const seen = new Map();
    for (const row of key === "sf" ? swiftIcons(icons) : icons) {
      const glyph = row[key];
      if (!glyph) continue;
      const previous = seen.get(glyph);
      if (previous && !(previous.basic && row.basic)) {
        errors.push("Duplicate " + key + " glyph " + glyph + ": " + previous.id + ", " + row.id);
      }
      seen.set(glyph, row);
    }
  }
}

function checkComponents(root, components, web, swift, errors) {
  const files = new Set();
  for (const row of components) {
    const { testdata } = row;
    for (const file of [...row.react, ...row.swift, ...testdata ? [testdata] : []]) {
      if (!statSync(join(root, file), { throwIfNoEntry: false })?.isFile()) {
        errors.push(row.id + ": missing file " + file);
      }
      files.add(file);
    }
    if (!testdata) continue;
    for (const [platform, scan] of [["web", web], ["Swift", swift]]) {
      const found = [...scan.tests].some(text => text.replace(/^(?:\.\.?\/)+/, "") === testdata);
      if (!found) errors.push(row.id + ": no " + platform + " test references " + testdata);
    }
  }
  for (const file of [...web.components, ...swift.components]) {
    if (!files.has(file)) errors.push("Unregistered agent component: " + file);
  }
}

const baseline = "design/parity-baseline.json";
const key = ({ file, sf }) => JSON.stringify({ file, sf });

function checkBaseline(root, hits, update, errors) {
  const file = join(root, baseline);
  const rows = JSON.parse(readFileSync(file, "utf8"));
  if (!Array.isArray(rows)) throw new Error("Invalid " + baseline);
  const remaining = new Map();
  for (const row of rows) {
    if (!row || Object.keys(row).length !== 2 || ![row.file, row.sf].every(s => typeof s === "string" && s.length)) {
      throw new Error("Invalid entry in " + baseline);
    }
    remaining.set(key(row), (remaining.get(key(row)) ?? 0) + 1);
  }
  for (const hit of hits) {
    const count = remaining.get(key(hit));
    if (count) remaining.set(key(hit), count - 1);
    else errors.push(hit.file + ":" + hit.line + " unregistered SF Symbol: " + hit.sf);
  }
  if (update) {
    if (errors.length) errors.push("Refusing to update " + baseline + " with new violations.");
    else writeFileSync(file, JSON.stringify(hits.map(key).sort().map(s => JSON.parse(s)), null, 2) + "\n");
  } else {
    for (const [entry, count] of remaining) {
      if (count) errors.push("Stale baseline entry (x" + count + "), run --update-baseline: " + entry);
    }
  }
}

export function checkParity(root, args, { allowPending = process.env.ALLOW_PENDING, warn = console.warn } = {}) {
  if (args.length > 1 || args.some(arg => !["--dist", "--update-baseline"].includes(arg))) {
    throw new Error("Usage: node scripts/check-parity.mjs [--dist | --update-baseline]");
  }
  const icons = loadRegistry(root, "icons");
  const components = loadRegistry(root, "components");
  let pending = 0;
  for (const [kind, rows] of [["icon", icons], ["component", components]]) {
    for (const row of rows) {
      if (row.status !== "pending") continue;
      pending++;
      warn("warning: pending " + kind + " " + row.id + " (" + row.meaning + "): " + row.notes);
    }
  }
  // Do not install the renderer just to build server binaries.
  if (args.includes("--dist")) {
    if (pending && allowPending !== "1") throw new Error("Blocked dist: " + pending + " pending rows. Override with ALLOW_PENDING=1.");
    return "Dist parity check passed: " + pending + " pending.";
  }

  generateIcons(root, icons, true);
  generateComponents(root, components, true);
  // Web and iOS draw the same agent logos (multiplatform 3.6). Registry-only fixtures have none.
  if (existsSync(join(root, AGENT_LOGOS))) generateAgentLogos(root, true);
  const errors = [];
  const web = scanWeb(root, errors);
  const swift = scanSwift(root, new Set(swiftIcons(icons).map(row => row.sf)));
  checkIcons(icons, web.exports, errors);
  checkComponents(root, components, web, swift, errors);
  checkBaseline(root, swift.hits, args.includes("--update-baseline"), errors);
  if (errors.length) throw new Error(errors.join("\n"));
  return `Parity check passed: ${icons.length} icons, ${components.length} components, ${swift.hits.length} known SF literals, ${pending} pending.`;
}

if (import.meta.main) {
  try {
    console.log(checkParity(join(import.meta.dirname, ".."), process.argv.slice(2)));
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
