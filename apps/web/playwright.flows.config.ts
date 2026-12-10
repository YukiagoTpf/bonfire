import { defineConfig } from "@playwright/test";

const origin = "http://127.0.0.1:4321";

export default defineConfig({
  testDir: "e2e/flows",
  outputDir: "e2e/results/flows",
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  timeout: 30_000,
  use: { baseURL: origin, locale: "zh-CN", reducedMotion: "reduce" },
  webServer: {
    command: "npm run dev -- --mode flows --host 127.0.0.1 --port 4321 --strictPort",
    url: `${origin}/e2e/flows/app.html`,
    reuseExistingServer: false,
  },
});
