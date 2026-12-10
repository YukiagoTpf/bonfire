import { defineConfig, devices } from "@playwright/test";

import { BASELINE_DIR, UPDATING } from "./e2e/baselines";

// The gallery scan (docs/web-ui.md section 7): every gallery state at three
// widths, light and dark, in the preview build served on its own port, so
// it never touches a dev server someone is using. Playwright starts the
// server and stops it when the run ends.
//
// Screenshot baselines are not in git (e2e/baselines.ts): they are
// compared only where they exist, for the platform they were made on, and
// written only with UPDATE_BASELINES=1, when the coordinator agrees.

// SCAN_PORT lets two worktrees scan at the same time without sharing a server.
const PORT = Number(process.env.SCAN_PORT ?? 4319);

export default defineConfig({
  testDir: "e2e",
  testIgnore: ["**/live/**", "**/flows/**"],
  outputDir: "e2e/results",
  snapshotPathTemplate: `${BASELINE_DIR}/{platform}/{arg}{ext}`,
  updateSnapshots: UPDATING ? "all" : "none",
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  retries: 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never", outputFolder: "e2e/report" }]] : [["list"]],
  timeout: 10 * 60_000,
  expect: {
    // Two runs on one machine give the same bytes, so a few stray pixels
    // at most; a ratio let a whole new pill through on a 1280 frame.
    toHaveScreenshot: { maxDiffPixels: 20, threshold: 0.2, animations: "disabled", caret: "hide", scale: "css" },
  },
  use: {
    baseURL: `http://127.0.0.1:${PORT}`,
    locale: "zh-CN",
    colorScheme: "light",
    deviceScaleFactor: 1,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"], deviceScaleFactor: 1 } }],
  webServer: {
    command: `npm run build:preview && npm run build:review && npx vite preview --mode preview --outDir dist-preview --host 127.0.0.1 --port ${PORT} --strictPort`,
    url: `http://127.0.0.1:${PORT}/dev/gallery`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: "ignore",
    stderr: "pipe",
  },
});
