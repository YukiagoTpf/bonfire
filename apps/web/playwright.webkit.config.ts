import { defineConfig, devices } from "@playwright/test";

export default defineConfig({
  testDir: "e2e/live",
  outputDir: "e2e/results/webkit",
  timeout: 180_000,
  projects: [{
    name: "webkit",
    use: { ...devices["Desktop Safari"], locale: "zh-CN", ignoreHTTPSErrors: true },
  }],
});
