// Route parsing and URL builders for dev, preview and static review builds.
// - Preview & dev default to pathname routes (`/dev/gallery/...`, `/dev/frame/...`,
//   `/dev/review`) so existing Playwright specs and `vite preview` keep working.
// - Static review builds (`npm run build:review`, `BONFIRE_REVIEW === true`,
//   `base: "./"`) default to hash routes (`#/review`, `#/gallery/...`, `#/frame/...`)
//   so the output folder runs from any sub-path on any static file host without
//   server-side SPA rewrites. Both modes understand hash routes too.

export type DevRoute =
  | { kind: "app" }
  | { kind: "review"; search: string }
  | { kind: "gallery"; screen: string; state: string; search: string }
  | { kind: "frame"; screen: string; state: string; search: string };

export function usesHashRouting(hash = typeof window !== "undefined" ? window.location.hash : ""): boolean {
  return BONFIRE_REVIEW || hash.startsWith("#/");
}

/** Splits a `#/path?query` hash into pathname + search (including leading `?` if present). */
function splitHash(hash: string): { path: string; search: string } | null {
  if (!hash.startsWith("#/")) return null;
  const raw = hash.slice(1);
  const q = raw.indexOf("?");
  if (q < 0) return { path: raw, search: "" };
  return { path: raw.slice(0, q), search: raw.slice(q) };
}

/** Parses pathname, search and hash into a DevRoute. Pure; unit-tested in routes.test.ts. */
export function parseDevRoute(
  pathname: string,
  search: string,
  hash: string,
  opts: { dev?: boolean; reviewBuild?: boolean } = {},
): DevRoute {
  const fromHash = splitHash(hash);
  if (fromHash) {
    const parts = fromHash.path.split("/").filter(Boolean);
    const effectiveSearch = fromHash.search || search;
    if (parts[0] === "frame") {
      return { kind: "frame", screen: parts[1] ?? "", state: parts[2] ?? "", search: effectiveSearch };
    }
    if (parts[0] === "gallery") {
      return { kind: "gallery", screen: parts[1] ?? "main", state: parts[2] ?? "default", search: effectiveSearch };
    }
    return { kind: "review", search: effectiveSearch };
  }

  const parts = pathname.split("/").filter(Boolean);
  if (opts.dev && parts[0] === "app") return { kind: "app" };
  if (parts[0] === "dev" && parts[1] === "frame") {
    return { kind: "frame", screen: parts[2] ?? "", state: parts[3] ?? "", search };
  }
  if (parts[0] === "dev" && parts[1] === "review") {
    return { kind: "review", search };
  }
  if (parts[0] === "dev" && parts[1] === "gallery") {
    return { kind: "gallery", screen: parts[2] ?? "main", state: parts[3] ?? "default", search };
  }
  if (opts.reviewBuild) {
    return { kind: "review", search };
  }
  return { kind: "gallery", screen: parts[2] ?? "main", state: parts[3] ?? "default", search };
}

function querySuffix(params?: URLSearchParams | string): string {
  if (!params) return "";
  const str = typeof params === "string" ? params.replace(/^\?/u, "") : params.toString();
  return str ? `?${str}` : "";
}

/** Builds a link to the side-by-side review index. */
export function reviewHref(params?: URLSearchParams | string, hashMode = usesHashRouting()): string {
  const q = querySuffix(params);
  return hashMode ? `#/review${q}` : `/dev/review${q}`;
}

/** Builds a link to a gallery state. */
export function galleryHref(screen: string, state: string, params?: URLSearchParams | string, hashMode = usesHashRouting()): string {
  const q = querySuffix(params);
  return hashMode ? `#/gallery/${screen}/${state}${q}` : `/dev/gallery/${screen}/${state}${q}`;
}

/**
 * Builds an iframe/standalone URL for a single frame.
 * In hash mode, preserves `basePathname` (e.g. `/team/review/` or `/team/review/index.html`)
 * so iframes always fetch the same-origin static `index.html` under any sub-path.
 */
export function frameHref(
  screen: string,
  state: string,
  params?: URLSearchParams | string,
  hashMode = usesHashRouting(),
  basePathname = typeof window !== "undefined" ? window.location.pathname : "/",
): string {
  const q = querySuffix(params);
  if (!hashMode) return `/dev/frame/${screen}/${state}${q}`;
  return `${basePathname}#/frame/${screen}/${state}${q}`;
}
