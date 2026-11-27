import { defineConfig } from "@playwright/test";

// BASE_URL is the stack's LOOM_PUBLIC_URL (https://loom-e2e.test:8443). Caddy uses its
// internal CA there, so the certificate is untrusted.
const use = {
  baseURL: process.env.BASE_URL,
  ignoreHTTPSErrors: true,
  viewport: { width: 1280, height: 900 },
  screenshot: "only-on-failure",
  launchOptions: { args: ["--mute-audio"] },
};

// "main" runs first; deploy/e2e/run.sh then restarts sync and runs "persist", which
// reads the board that skeleton.spec.mjs left in out/state.json.
export default defineConfig({
  testDir: "./specs",
  outputDir: "./out/results",
  timeout: 45_000,
  retries: 0,
  workers: 1,
  reporter: [["list"]],
  use,
  projects: [
    { name: "main", testIgnore: /persist\.spec\.mjs$/ },
    { name: "persist", testMatch: /persist\.spec\.mjs$/ },
  ],
});
