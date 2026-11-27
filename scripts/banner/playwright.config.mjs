import { defineConfig } from "@playwright/test";

// Used by scripts/banner/run.sh, which mounts this directory at /e2e/banner inside the Playwright
// container so that @playwright/test resolves from test/e2e/node_modules.
export default defineConfig({
  testDir: ".",
  testMatch: /banner\.spec\.mjs$/,
  outputDir: "/tmp/banner-results",
  timeout: 120_000,
  workers: 1,
  reporter: [["list"]],
  use: { baseURL: process.env.BASE_URL, ignoreHTTPSErrors: true, launchOptions: { args: ["--mute-audio"] } },
});
