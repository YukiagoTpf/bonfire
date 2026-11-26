// Proves the production build leaves the gallery and the fixtures out
// (docs/web-ui.md section 6) and keeps its Content-Security-Policy, and that the
// preview build has them (so the check itself can see them).
// Run after `npm run build` and `npm run build:preview`.
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

const MARKERS = ["Bonfire gallery", "这是演示数据", "acme-api", "/home/me/"];

function readAll(dir: string): string {
  let text = "";
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) text += readAll(path);
    else if (/\.(?:js|css|html)$/u.test(name)) text += readFileSync(path, "utf8");
  }
  return text;
}

const failures: string[] = [];

for (const dir of ["dist", "dist-preview"]) {
  if (!existsSync(dir)) failures.push(`${dir}/ is missing: run npm run build and npm run build:preview first`);
}

if (failures.length === 0) {
  const production = readAll("dist");
  const preview = readAll("dist-preview");
  for (const marker of MARKERS) {
    if (production.includes(marker)) failures.push(`production build contains "${marker}": the gallery or fixtures leaked in`);
    if (!preview.includes(marker)) failures.push(`preview build lacks "${marker}": the check cannot see what it looks for`);
  }
  const html = readFileSync("dist/index.html", "utf8");
  if (!html.includes('http-equiv="Content-Security-Policy"') || !html.includes("script-src 'self'")) {
    failures.push("dist/index.html has no Content-Security-Policy with script-src 'self'");
  }
}

if (failures.length > 0) {
  for (const failure of failures) console.error(`check-bundle: ${failure}`);
  process.exit(1);
}
console.log("check-bundle: production build has no gallery or fixtures and keeps its CSP");
