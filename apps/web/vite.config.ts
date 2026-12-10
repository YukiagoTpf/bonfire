import { fileURLToPath } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import type { Plugin, UserConfig } from "vite";
import { defineConfig } from "vitest/config";

import { devProxyAllows } from "./scripts/devHub";

// Agent output must never run in the page (docs/redesign.md section 13 #9):
// Markdown has no raw HTML, and the built page allows only its own scripts.
// Agent HTML goes into a sandboxed iframe from a blob: URL. Dev mode skips
// this because Vite's hot reload needs inline scripts. Kept the same as the
// header the hub serves the page with (internal/hub/web.go), less
// frame-ancestors, which a <meta> cannot set: a page under both gets what
// both allow. 'self' covers the WebSocket to the page's own host.
const CSP = [
  "default-src 'self'",
  "script-src 'self'",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:",
  "font-src 'self'",
  "media-src 'self' blob:",
  "connect-src 'self' https: wss:",
  "object-src 'none'",
  "base-uri 'none'",
  "form-action 'none'",
];

const ANDROID_CSP = [
  "default-src 'self'",
  "script-src 'self'",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:",
  "media-src 'self' blob:",
  "connect-src 'self'",
  "object-src 'none'",
  "base-uri 'none'",
  "form-action 'none'",
  "frame-src 'none'",
  "worker-src 'none'",
];

function contentSecurityPolicy(preview: boolean, android: boolean): Plugin {
  // The preview gallery frames its own fixture pages on the same origin.
  const frameSources = preview ? "'self' blob:" : "blob:";
  const policy = (android ? ANDROID_CSP : [...CSP, `frame-src ${frameSources}`]).join("; ");
  return {
    name: "bonfire-csp",
    apply: "build",
    transformIndexHtml(html) {
      return html.replace(
        "<head>",
        `<head>\n    <meta http-equiv="Content-Security-Policy" content="${policy}" />`,
      );
    },
  };
}

/**
 * The development server only (docs/web-ui.md 8): passes /v1 (HTTP and
 * the WebSocket) to the Firelink in BONFIRE_DEV_HUB, so the app runs
 * against a real hub before it is served by one. With BONFIRE_DEV_TOKEN it
 * signs the requests as that device (`firelink kindle device`), and
 * BONFIRE_DEV_DEVICE_ID says who to the page, so there is nothing to pair.
 * Origin is the hub's own: it takes a WebSocket only from its own origin.
 * Requests from any page but the dev server's own are turned away first.
 * None of this is in a build.
 */
function devHub(): UserConfig["server"] {
  const target = process.env.BONFIRE_DEV_HUB;
  if (!target) return undefined;
  const token = process.env.BONFIRE_DEV_TOKEN;
  const origin = new URL(target).origin;
  return {
    proxy: {
      "/v1": {
        target,
        changeOrigin: true,
        ws: true,
        headers: { origin, ...(token ? { authorization: `Bonfire ${token}` } : {}) },
        // Only the dev server's own page (scripts/devHub.ts): 403 for a request, 404 for a WebSocket (Vite's only answer there).
        bypass: (req, res) => {
          const site = req.headers["sec-fetch-site"];
          const ok = devProxyAllows({ host: req.headers.host, origin: req.headers.origin, method: req.method, upgrade: !res, fetchSite: Array.isArray(site) ? site[0] : site });
          if (ok) return undefined;
          if (!res) return false;
          res.statusCode = 403;
          res.end("not from this dev server's page");
          return req.url ?? "/";
        },
      },
    },
  };
}

// Build modes (docs/web-ui.md):
// - `vite` (development): the app, the gallery and the fixtures;
// - `vite build` (production): the app only; the gallery and fixtures are
//   left out (scripts/check-bundle.ts proves it);
// - `vite build --mode preview`: the gallery and demo for Playwright scan &
//   `vite preview`, in dist-preview/;
// - `vite build --mode review`: self-contained static UI review bundle
//   (relative asset URLs, hash routing, fake data only) in dist-review/;
// - desktop / android: bundle the corresponding native shell entry.
const source = fileURLToPath(new URL("./src", import.meta.url));

function appVersion(mode: string, command: "build" | "serve"): string {
  const version = process.env.BONFIRE_VERSION;
  if (mode === "android" && command === "build") {
    const androidVersion = version?.trim();
    if (!androidVersion || androidVersion === "dev") {
      throw new Error("Android build requires BONFIRE_VERSION set to the APK versionName");
    }
    return androidVersion;
  }
  return version ?? "dev";
}

export default defineConfig(({ mode, command }) => mode === "desktop-main" ? {
  resolve: { alias: { "@": source } },
  build: {
    outDir: "../desktop/resources/relay",
    emptyOutDir: true,
    lib: { entry: fileURLToPath(new URL("./src/desktop/relayProtocol.ts", import.meta.url)), formats: ["cjs"], fileName: () => "protocol.cjs" },
  },
} : ({
  base: mode === "review" ? "./" : "/",
  plugins: [react(), tailwindcss(), contentSecurityPolicy(mode === "preview" || mode === "review", mode === "android")],
  server: command === "serve" && mode !== "android" && mode !== "flows" ? devHub() : undefined,
  resolve: {
    alias: { "@": source },
  },
  define: {
    BONFIRE_GALLERY: JSON.stringify(mode !== "production" && mode !== "desktop" && mode !== "android"),
    BONFIRE_REVIEW: JSON.stringify(mode === "review"),
    BONFIRE_DEV_DEVICE_ID: JSON.stringify(command === "serve" ? (process.env.BONFIRE_DEV_DEVICE_ID ?? "") : ""),
    BONFIRE_APP_VERSION: JSON.stringify(appVersion(mode, command)),
  },
  build: {
    outDir: ["desktop", "android", "review", "preview"].includes(mode) ? `dist-${mode}` : "dist",
    rolldownOptions: mode === "desktop" || mode === "android" ? {
      input: fileURLToPath(new URL(`./${mode}.html`, import.meta.url)),
    } : undefined,
    emptyOutDir: true,
    sourcemap: mode === "preview",
    // The preview and review builds carry every fixture and screen in one bundle on purpose.
    chunkSizeWarningLimit: mode === "preview" || mode === "review" ? 2000 : 500,
  },
  test: {
    environment: "node",
    include: ["src/**/*.test.{ts,tsx}", "lint/**/*.test.ts", "scripts/**/*.test.ts"],
    testTimeout: 30_000,
  },
}));
