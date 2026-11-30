// Proves the production build leaves the gallery and the fixtures out
// (docs/web-ui.md section 6) and keeps its Content-Security-Policy, and that the
// preview build has them (so the check itself can see them). Also that the
// development server's hub access (BONFIRE_DEV_*, a token added to
// requests) is in neither build, and that the production build has the
// real connection.
// Run after `npm run build` and `npm run build:preview`.
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

const MARKERS = ["Bonfire gallery", "这是演示数据", "acme-api", "/home/me/", "data-desktop-review"];

/**
 * Only ever on the development server (vite.config.ts devHub).
 * Production multi-space web clients legitimately send runtime Authorization
 * headers for cross-origin extra spaces, so we guard against dev-proxy code
 * and baked-in tokens rather than the generic header name.
 */
const DEV_ONLY = [/BONFIRE_DEV_/u, /devProxyAllows/u, /Bonfire [A-Za-z0-9_-]{16,}/u];

/** Matches Vite's default 500 kB chunk budget (1 kB = 1000 bytes in Vite's reporter). */
const MAX_CHUNK_BYTES = 500_000;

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

for (const dir of ["dist", "dist-preview", "dist-review"]) {
  if (!existsSync(dir)) failures.push(`${dir}/ is missing: run npm run build, npm run build:preview and npm run build:review first`);
}

if (failures.length === 0) {
  const production = readAll("dist");
  const preview = readAll("dist-preview");
  const review = readAll("dist-review");
  for (const marker of MARKERS) {
    if (production.includes(marker)) failures.push(`production build contains "${marker}": the gallery or fixtures leaked in`);
    if (!preview.includes(marker)) failures.push(`preview build lacks "${marker}": the check cannot see what it looks for`);
    if (!review.includes(marker)) failures.push(`review build lacks "${marker}": the check cannot see what it looks for`);
  }
  for (const [name, text] of [["production", production], ["preview", preview], ["review", review]] as const) {
    for (const pattern of DEV_ONLY) {
      if (pattern.test(text)) failures.push(`${name} build matches ${pattern}: the dev server's hub access leaked in`);
    }
  }
  if (!production.includes("/v1/client")) failures.push("production build lacks /v1/client: the real connection is missing");
  const reviewHtml = readFileSync("dist-review/index.html", "utf8");
  if (!reviewHtml.includes('http-equiv="Content-Security-Policy"') || !reviewHtml.includes("frame-src 'self' blob:")) {
    failures.push("dist-review/index.html has no Content-Security-Policy allowing same-origin review iframes");
  }
  const reviewScripts = [...reviewHtml.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/giu)];
  if (reviewScripts.length === 0) failures.push("dist-review/index.html has no <script> tag");
  for (const [, attrs = "", body = ""] of reviewScripts) {
    if (body.trim() !== "") failures.push("dist-review/index.html contains an inline <script>");
    const src = /\bsrc="([^"]+)"/iu.exec(attrs)?.[1];
    if (!src || !src.startsWith("./assets/")) {
      failures.push(`dist-review/index.html <script> src must be relative ./assets/... for sub-path hosting, got "${src ?? ""}"`);
    }
  }
  const reviewLinks = [...reviewHtml.matchAll(/<link\b([^>]*)>/giu)];
  for (const [, attrs = ""] of reviewLinks) {
    const href = /\bhref="([^"]+)"/iu.exec(attrs)?.[1];
    if (href && href.startsWith("/")) {
      failures.push(`dist-review/index.html <link> href must be relative for sub-path hosting, got "${href}"`);
    }
  }
  const html = readFileSync("dist/index.html", "utf8");
  if (!html.includes('http-equiv="Content-Security-Policy"') || !html.includes("script-src 'self'")) {
    failures.push("dist/index.html has no Content-Security-Policy with script-src 'self'");
  }
  // Under script-src 'self', every <script> in index.html must be an external same-origin module with no inline code.
  const scripts = [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/giu)];
  if (scripts.length === 0) failures.push("dist/index.html has no <script> tag");
  const entryPaths: string[] = [];
  for (const [, attrs = "", body = ""] of scripts) {
    if (body.trim() !== "") failures.push("dist/index.html contains an inline <script>, which CSP script-src 'self' blocks");
    const src = /\bsrc="([^"]+)"/iu.exec(attrs)?.[1];
    if (!src || !src.startsWith("/assets/")) failures.push(`dist/index.html <script> src must be same-origin /assets/..., got "${src ?? ""}"`);
    else entryPaths.push(src.replace(/^\//u, ""));
  }
  // Every production JS chunk stays under the 500 kB limit, and the entry script stays free of lazy hub/markdown/terminal stacks.
  const assetsDir = join("dist", "assets");
  const jsFiles = existsSync(assetsDir) ? readdirSync(assetsDir).filter((n) => n.endsWith(".js")) : [];
  if (jsFiles.length < 3) failures.push(`expected code-split production JS chunks, found only ${jsFiles.length}`);
  for (const name of jsFiles) {
    const size = statSync(join(assetsDir, name)).size;
    if (size > MAX_CHUNK_BYTES) {
      failures.push(`production chunk dist/assets/${name} is ${(size / 1000).toFixed(2)} kB (> 500 kB)`);
    }
  }
  const entryCode = entryPaths.map((p) => (existsSync(join("dist", p)) ? readFileSync(join("dist", p), "utf8") : "")).join("\n");
  // Heavy lazy-loaded stacks must live in separate async chunks, not in the initial entry script.
  const LAZY_STACKS: ReadonlyArray<[string, string]> = [
    ["sessionSnapshot", "hub transport / protobuf"],
    ["gfmAutolinkLiteral", "markdown parser"],
    ["xterm-screen", "terminal emulator"],
    ["记一条流水", "project page / ledger"],
    ["已安装插件", "plugins management page"],
  ];
  for (const [marker, label] of LAZY_STACKS) {
    if (!production.includes(marker)) failures.push(`production build lacks "${marker}" (${label}): lazy-chunk check cannot verify it`);
    if (entryCode.includes(marker)) failures.push(`initial entry chunk bundles "${marker}" (${label}): should load lazily`);
  }
}

if (failures.length > 0) {
  for (const failure of failures) console.error(`check-bundle: ${failure}`);
  process.exit(1);
}
console.log("check-bundle: production build is split under 500 kB/chunk, has no inline scripts, gallery, fixtures or dev hub access, has the real connection and keeps its CSP");
