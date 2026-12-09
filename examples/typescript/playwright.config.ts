import { defineConfig, devices } from "@playwright/test";

// The smoke test runs against the app the config starts itself (HOME-16).
export default defineConfig({
  testDir: "tests",
  retries: 1,
  use: { baseURL: "http://127.0.0.1:4173" },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: {
    command: "npm run build && npm start",
    url: "http://127.0.0.1:4173/healthz",
    reuseExistingServer: false,
    timeout: 60_000,
  },
});
