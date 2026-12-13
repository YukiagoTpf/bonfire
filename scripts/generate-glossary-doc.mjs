// Adapted from Cindy's scripts/generate-glossary-doc.mjs and shared/glossary-doc.mjs.
// Copyright 2026 XD Inc. Apache-2.0. Changed for a single Chinese UI glossary.
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const line = value => typeof value === "string" && /^\S(?:[^\r\n]*\S)?$/.test(value);
const only = (object, keys) => Object.keys(object).every(key => keys.includes(key));

export function loadGlossary(root) {
  const data = JSON.parse(readFileSync(join(root, "copy/glossary.json"), "utf8"));
  if (data.$schema !== "./glossary.schema.json" || !only(data, ["$schema", "terms"]) ||
      !Array.isArray(data.terms) || !data.terms.length) throw new Error("Invalid or empty copy/glossary.json");

  const ids = new Set();
  for (const term of data.terms) {
    const { id, canonical, status, forbidden, alsoAllowed, notes, section } = term;
    if (!only(term, ["id", "canonical", "status", "forbidden", "alsoAllowed", "notes", "section"]) ||
        !line(id) || !/^[a-z0-9]+(-[a-z0-9]+)*$/.test(id) || ids.has(id) ||
        !line(canonical) || !["approved", "deprecated"].includes(status) ||
        !Array.isArray(alsoAllowed) || !alsoAllowed.every(line) || new Set(alsoAllowed).size !== alsoAllowed.length ||
        !Array.isArray(forbidden) || !forbidden.every(v => only(v, ["text", "reason"]) && line(v.text) && line(v.reason) &&
          ![canonical, ...alsoAllowed].includes(v.text)) ||
        (notes !== undefined && !line(notes)) || !/^11\.\d+$/.test(section) || typeof section !== "string") {
      throw new Error("Invalid or duplicate glossary term: " + id);
    }
    ids.add(id);
  }
  return data;
}

function cell(value) {
  return (value || "—").replaceAll("\\", "\\\\").replaceAll("|", "\\|").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
}

export function renderDoc({ terms }) {
  const lines = [
    "<!-- generated, edit copy/glossary.json -->",
    "# 界面词表",
    "",
    "本页由 [词表](../copy/glossary.json) 生成。改词后运行 `node scripts/generate-glossary-doc.mjs`。",
    "节号对应[界面规范](ui-guidelines.md)第 11 节。结合语境逐条修改，禁止用词表批量替换。",
    "",
    "| 用词 | 状态 | 也可用 | 禁用写法和原因 | 语境 | 节号 | ID |",
    "| --- | --- | --- | --- | --- | --- | --- |",
  ];
  for (const term of terms) {
    const reasons = term.forbidden.map(v => "「" + v.text + "」" + v.reason).join(" ");
    const row = [term.canonical, term.status === "approved" ? "采用" : "禁用", term.alsoAllowed.join("、"),
      reasons, term.notes, term.section, term.id];
    lines.push("| " + row.map(cell).join(" | ") + " |");
  }
  return lines.join("\n") + "\n";
}

export function checkDoc(root, glossary) {
  const file = join(root, "docs/glossary.md");
  if (!existsSync(file) || readFileSync(file, "utf8").replaceAll("\r\n", "\n") !== renderDoc(glossary)) {
    throw new Error("Stale docs/glossary.md. Run node scripts/generate-glossary-doc.mjs");
  }
}

if (import.meta.main) {
  const root = join(import.meta.dirname, "..");
  const glossary = loadGlossary(root);
  if (process.argv.includes("--check")) checkDoc(root, glossary);
  else writeFileSync(join(root, "docs/glossary.md"), renderDoc(glossary));
}
