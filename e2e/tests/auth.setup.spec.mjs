import fs from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import {
  ADMIN_STORAGE_STATE,
  ADMIN_USER,
  APP_URL,
  loginViaAuthelia,
  rawAppFetch,
} from "./helpers.mjs";

test("authenticate admin via Authelia OIDC and persist storageState", async ({ page }) => {
  const preAuth = await rawAppFetch("GET", "/who/");
  expect(preAuth.status).toBe(200);
  expect(preAuth.text).toContain("Continue with OIDC");
  expect(preAuth.text).not.toContain("/api/v1/");
  expect(preAuth.text).not.toContain("/who/assets/");

  await loginViaAuthelia(page, ADMIN_USER);

  await expect(page).toHaveURL(`${APP_URL}/who/#/overview`);
  await expect(
    page.getByRole("heading", { name: "Overview", level: 1 }),
  ).toBeVisible();

  const desktopSidebar = page.locator('aside[aria-label="Main navigation"]');
  await expect(desktopSidebar.getByText(ADMIN_USER.email)).toBeVisible();

  const cookies = await page.context().cookies(`${APP_URL}/who/`);
  expect(cookies.some((c) => c.name === "who_session" && Boolean(c.value))).toBe(true);

  fs.mkdirSync(path.dirname(ADMIN_STORAGE_STATE), { recursive: true });
  await page.context().storageState({ path: ADMIN_STORAGE_STATE });
  expect(fs.existsSync(ADMIN_STORAGE_STATE)).toBe(true);
});
