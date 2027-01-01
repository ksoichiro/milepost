import { defineConfig, devices } from "@playwright/test";

// The flows run against the real binary (bin/milepost, built by `make build`),
// started and seeded by global-setup.ts. No webServer: the port is only known
// at run time, so the setup publishes it through MILEPOST_E2E_URL.
export default defineConfig({
  testDir: "e2e",
  // Playwright empties this directory at the start of a run. The default,
  // test-results itself, also holds the state of scripts/verify-server.sh, which
  // could then no longer stop the server it had started.
  outputDir: "test-results/playwright",
  globalSetup: "./e2e/global-setup.ts",
  globalTeardown: "./e2e/global-teardown.ts",
  // The flows mutate the one seeded database, so they run one at a time.
  workers: 1,
  fullyParallel: false,
  // The flows leave their changes in the shared database, so each one reads its
  // starting state instead of assuming a fresh seed and uses unique titles.
  // That is what lets a retry pass.
  retries: process.env.CI ? 1 : 0,
  reporter: [["list"], ["html", { open: "never" }]],
  use: {
    trace: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
