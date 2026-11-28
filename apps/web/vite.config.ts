import { fileURLToPath } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import type { Plugin, UserConfig } from "vite";
import { defineConfig } from "vitest/config";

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
  "connect-src 'self'",
  "frame-src blob:",
  "object-src 'none'",
  "base-uri 'none'",
  "form-action 'none'",
].join("; ");

function contentSecurityPolicy(): Plugin {
  return {
    name: "bonfire-csp",
    apply: "build",
    transformIndexHtml(html) {
      return html.replace(
        "<head>",
        `<head>\n    <meta http-equiv="Content-Security-Policy" content="${CSP}" />`,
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
      },
    },
  };
}

// Three builds (docs/web-ui.md):
// - `vite` (development): the app, the gallery and the fixtures;
// - `vite build` (production): the app only; the gallery and fixtures are
//   left out (scripts/check-bundle.ts proves it);
// - `vite build --mode preview`: the gallery and demo for the user to click
//   through, in dist-preview/.
export default defineConfig(({ mode, command }) => ({
  plugins: [react(), tailwindcss(), contentSecurityPolicy()],
  server: command === "serve" ? devHub() : undefined,
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  define: {
    BONFIRE_GALLERY: JSON.stringify(mode !== "production"),
    BONFIRE_DEV_DEVICE_ID: JSON.stringify(command === "serve" ? (process.env.BONFIRE_DEV_DEVICE_ID ?? "") : ""),
    BONFIRE_APP_VERSION: JSON.stringify(process.env.BONFIRE_VERSION ?? "dev"),
  },
  build: {
    outDir: mode === "preview" ? "dist-preview" : "dist",
    emptyOutDir: true,
    sourcemap: mode === "preview",
    // The preview carries every fixture and screen in one bundle on purpose.
    chunkSizeWarningLimit: mode === "preview" ? 2000 : 500,
  },
  test: {
    environment: "node",
    include: ["src/**/*.test.{ts,tsx}", "lint/**/*.test.ts"],
    testTimeout: 30_000,
  },
}));
