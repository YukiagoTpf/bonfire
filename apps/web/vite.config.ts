import { fileURLToPath } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import type { Plugin } from "vite";
import { defineConfig } from "vitest/config";

// Agent output must never run in the page (docs/redesign.md section 13 #9):
// Markdown has no raw HTML, and the built page allows only its own scripts.
// Agent HTML goes into a sandboxed iframe from a blob: URL. Dev mode skips
// this because Vite's hot reload needs inline scripts.
const CSP = [
  "default-src 'self'",
  "script-src 'self'",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:",
  "font-src 'self'",
  "connect-src 'self' ws: wss:",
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

// Three builds (docs/web-ui.md):
// - `vite` (development): the app, the gallery and the fixtures;
// - `vite build` (production): the app only; the gallery and fixtures are
//   left out (scripts/check-bundle.ts proves it);
// - `vite build --mode preview`: the gallery and demo for the user to click
//   through, in dist-preview/.
export default defineConfig(({ mode }) => ({
  plugins: [react(), tailwindcss(), contentSecurityPolicy()],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  define: {
    BONFIRE_GALLERY: JSON.stringify(mode !== "production"),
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
