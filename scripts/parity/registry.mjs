import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const line = s => typeof s === "string" && /^\S(?:[^\r\n]*\S)?$/.test(s);
const list = (items, valid) => Array.isArray(items) && items.every(valid) && new Set(items).size === items.length;
const name = s => line(s) && /^[A-Z][A-Za-z0-9]*$/.test(s);
const path = (s, pattern) => line(s) && !/(?:^|\/)\.{0,2}\//.test(s) && pattern.test(s);
const basic = new Set(["chevron.left", "chevron.right", "chevron.down", "chevron.up", "xmark", "ellipsis.circle"]);
const basicLucide = new Set(["ChevronLeft", "ChevronRight", "ChevronDown", "ChevronUp", "X", "Ellipsis"]);

function validIcon({ sf, sfFilled, lucide, react, aliases, basic: isBasic, status }) {
  return (sf === null || (line(sf) && /^[a-z0-9]+(\.[a-z0-9]+)*$/.test(sf))) &&
    (sfFilled === undefined || (sf && !sf.endsWith(".fill") && sfFilled === sf + ".fill")) &&
    ((react === null && lucide === null && sf && aliases === undefined) ||
      (name(react) && name(lucide) && (aliases === undefined || (list(aliases, name) && aliases.length)))) &&
    typeof isBasic === "boolean" && (!isBasic || (basic.has(sf) && basicLucide.has(lucide))) &&
    (status !== "ok" || (sf && react));
}

function validComponent({ react, swift, gallery, preview, testdata, status }) {
  return list(react, s => path(s, /^apps\/web\/src\/[\w./+-]+\.[jt]sx?$/)) &&
    list(swift, s => path(s, /^apps\/apple\/Bonfire\/[\w./+-]+\.swift$/)) &&
    list(gallery, line) && list(preview, line) &&
    (testdata === null || path(testdata, /^testdata\/[\w./-]+\.json$/)) &&
    (status !== "ok" || (react.length && swift.length));
}

export function loadRegistry(root, key) {
  const data = JSON.parse(readFileSync(join(root, "design", key + ".json"), "utf8"));
  const rows = data?.[key];
  if (!Array.isArray(rows) || !rows.length || Object.keys(data).length !== 2 || data.$schema !== "./" + key + ".schema.json") {
    throw new Error("Invalid or empty design/" + key + ".json");
  }
  const icons = key === "icons";
  const keys = ["id", "meaning", "status", "notes", "react",
    ...(icons ? ["sf", "sfFilled", "lucide", "aliases", "basic"] : ["swift", "testdata", "gallery", "preview"])];
  const ids = new Set();
  const meanings = new Set();
  for (const row of rows) {
    if (!row || !Object.keys(row).every(k => keys.includes(k)) ||
        !line(row.id) || !/^[a-z][A-Za-z0-9]*$/.test(row.id) || ids.has(row.id) ||
        !line(row.meaning) || meanings.has(row.meaning) ||
        !["ok", "pending", "exception"].includes(row.status) ||
        !(line(row.notes) || (row.status === "ok" && row.notes === "")) ||
        !(icons ? validIcon(row) : validComponent(row))) {
      throw new Error("Invalid or duplicate " + key + " entry (check sides, status and reason): " + row?.id);
    }
    ids.add(row.id);
    meanings.add(row.meaning);
  }
  if (icons && rows.some(row => row.sfFilled && ids.has(row.id + "Filled"))) {
    throw new Error("Duplicate Swift case for a filled icon");
  }
  return rows;
}

// An explicitly registered fill is a second rendering of the same meaning.
export function swiftIcons(icons) {
  return icons.filter(row => row.sf).flatMap(row => row.sfFilled
    ? [row, { id: row.id + "Filled", sf: row.sfFilled, basic: row.basic }]
    : [row]);
}

export function table(headers, rows) {
  const cell = s => (Array.isArray(s) ? s.join("、") : s)?.replaceAll("\\", "\\\\")
    .replaceAll("|", "\\|").replaceAll("<", "&lt;").replaceAll(">", "&gt;") || "—";
  return [headers, headers.map(() => "---"), ...rows].map(row => "| " + row.map(cell).join(" | ") + " |").join("\n") + "\n";
}

export function generate(root, key, outputs, check) {
  for (const [path, content] of Object.entries(outputs)) {
    const file = join(root, path);
    if (!check) writeFileSync(file, content);
    else if (!existsSync(file) || readFileSync(file, "utf8").replaceAll("\r\n", "\n") !== content) {
      throw new Error("Stale " + path + ". Run node scripts/generate-" + key + "-doc.mjs");
    }
  }
}
