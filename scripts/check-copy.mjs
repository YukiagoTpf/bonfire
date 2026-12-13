// Adapted from Cindy's scripts/check-i18n-glossary.mjs (Copyright 2026 XD Inc.,
// Apache-2.0). Check source literals and count repeated hits per file.
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { loadGlossary, checkDoc } from "./generate-glossary-doc.mjs";
import { extractJS, extractSwift, productionFile } from "./copy/strings.mjs";
import { checkText } from "./copy/rules.mjs";

const ios = "apps/apple/Bonfire";
const roots = ["apps/web/src", "apps/desktop/src", ios];

export function scan(root, glossary, iosOnly) {
  // Agent display names also occur in lookup tables outside visible controls.
  const names = new Set(glossary.terms.filter(t => t.section === "11.2").flatMap(t => t.forbidden.map(v => v.text)));
  const hits = [];
  let files = 0;
  for (const dir of iosOnly ? [ios] : roots) {
    for (const path of readdirSync(join(root, dir), { recursive: true }).sort()) {
      const file = dir + "/" + path.replaceAll("\\", "/");
      if (!productionFile(file)) continue;
      files++;
      const source = readFileSync(join(root, file), "utf8");
      let lines;
      try {
        lines = dir === ios ? extractSwift(source, names) : extractJS(file, source, names);
      } catch (error) {
        throw new Error(file + ": " + error.message);
      }
      for (const row of lines) {
        for (const { rule, message } of checkText(row, glossary)) {
          hits.push({ file, rule, text: row.text, line: row.line, message });
        }
      }
    }
  }
  return { hits, files };
}

function key({ file, rule, text }) {
  return JSON.stringify({ file, rule, text });
}

export function checkCopy(root, args) {
  const iosOnly = args.includes("--ios");
  const update = args.includes("--update-baseline");
  const allowGrow = args.includes("--allow-grow");
  if (args.some(arg => !["--ios", "--update-baseline", "--allow-grow"].includes(arg)) ||
      (allowGrow && !update) || (iosOnly && update)) {
    throw new Error("Usage: node scripts/check-copy.mjs [--ios | --update-baseline [--allow-grow]]");
  }

  const glossary = loadGlossary(root);
  checkDoc(root, glossary);
  const baseline = join(root, "copy/baseline.json");
  const entries = JSON.parse(readFileSync(baseline, "utf8"));
  if (!Array.isArray(entries)) throw new Error("Expected an array in copy/baseline.json");
  const remaining = new Map();
  for (const entry of entries) {
    if (!entry || Object.keys(entry).length !== 3 ||
        ![entry.file, entry.rule, entry.text].every(s => typeof s === "string" && s.length)) {
      throw new Error("Invalid copy/baseline.json entry: " + JSON.stringify(entry));
    }
    if (iosOnly && !entry.file.startsWith(ios + "/")) continue;
    const id = key(entry);
    remaining.set(id, (remaining.get(id) ?? 0) + 1);
  }

  const { hits, files } = scan(root, glossary, iosOnly);
  const errors = [];
  for (const hit of hits) {
    const id = key(hit);
    const count = remaining.get(id);
    if (count) remaining.set(id, count - 1);
    else errors.push(`${hit.file}:${hit.line} [${hit.rule}] ${hit.message} ${hit.text}`);
  }

  if (update) {
    if (errors.length && !allowGrow) {
      errors.push("Refusing to add entries without --allow-grow. Explain any growth in the commit.");
    } else {
      const sorted = hits.map(key).sort();
      writeFileSync(baseline, JSON.stringify(sorted.map(id => JSON.parse(id)), null, 2) + "\n");
      return `Updated copy/baseline.json: ${entries.length} -> ${hits.length}`;
    }
  } else {
    for (const [id, count] of remaining) {
      if (count) errors.push(`Stale entry (x${count}), remove it from the baseline: ${id}`);
    }
  }
  if (errors.length) throw new Error(errors.join("\n"));
  return `Copy check passed: ${files} files, ${glossary.terms.length} terms, ${hits.length} known violations.`;
}

if (import.meta.main) {
  try {
    console.log(checkCopy(join(import.meta.dirname, ".."), process.argv.slice(2)));
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
