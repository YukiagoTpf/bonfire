import { defineConfig } from "@playwright/test";

// FLOWS_PORT lets two worktrees run the flows at the same time.
const port = Number(process.env.FLOWS_PORT ?? 4321);
const origin = `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: "e2e/flows",
  outputDir: "e2e/results/flows",
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  timeout: 30_000,
  use: { baseURL: origin, locale: "zh-CN", reducedMotion: "reduce" },
  webServer: {
    command: `npm run dev -- --mode flows --host 127.0.0.1 --port ${port} --strictPort`,
    url: `${origin}/e2e/flows/app.html`,
    reuseExistingServer: false,
  },
});
