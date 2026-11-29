import path from "node:path";
import { defineConfig, devices } from "@playwright/test";

const e2eRoot = import.meta.dirname;
const adminStorageState = path.join(e2eRoot, ".auth", "admin.json");

export default defineConfig({
  testDir: path.join(e2eRoot, "tests"),
  fullyParallel: false,
  workers: 1,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 1 : 0,
  timeout: 30_000,
  expect: {
    timeout: 10_000,
  },
  reporter: [["list"], ["html", { open: "never" }]],
  use: {
    baseURL: "https://app.who.localhost:18443",
    ignoreHTTPSErrors: true,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    video: "retain-on-failure",
  },
  projects: [
    {
      name: "setup",
      testMatch: /.*\.setup\.spec\.mjs/,
      use: {
        ...devices["Desktop Chrome"],
        viewport: { width: 1280, height: 800 },
      },
    },
    {
      name: "unauthenticated",
      testMatch: /auth-security\.spec\.mjs/,
      dependencies: ["setup"],
      use: {
        ...devices["Desktop Chrome"],
        viewport: { width: 1280, height: 800 },
        storageState: { cookies: [], origins: [] },
      },
    },
    {
      name: "public-endpoints",
      testMatch: /public-endpoints\.spec\.mjs/,
      dependencies: ["setup"],
      use: {
        ...devices["Desktop Chrome"],
        viewport: { width: 1280, height: 800 },
        storageState: { cookies: [], origins: [] },
      },
    },
    {
      name: "desktop-ui",
      testMatch: [
        /navigation-and-overview\.spec\.mjs/,
        /records-and-drawer\.spec\.mjs/,
        /ddns-webhooks-touch\.spec\.mjs/,
        /logs-and-settings\.spec\.mjs/,
      ],
      dependencies: ["setup"],
      use: {
        ...devices["Desktop Chrome"],
        viewport: { width: 1280, height: 800 },
        storageState: adminStorageState,
      },
    },
    {
      name: "mobile-ui",
      testMatch: /mobile-layout\.spec\.mjs/,
      dependencies: ["setup"],
      use: {
        ...devices["Pixel 5"],
        viewport: { width: 390, height: 844 },
        screen: { width: 390, height: 844 },
        storageState: adminStorageState,
      },
    },
  ],
});
