import { expect, test } from "@playwright/test";
import {
  ADMIN_USER,
  APP_URL,
  DENIED_USER,
  apiFetch,
  loginViaAuthelia,
  rawAppFetch,
} from "./helpers.mjs";

test.describe("Auth & CSRF Security Boundaries", () => {
  test("pre-auth /who/ shell hides admin assets and API routes", async ({ page }) => {
    const res = await rawAppFetch("GET", "/who/");
    expect(res.status).toBe(200);
    expect(res.headers["cache-control"]).toBe("no-store");
    expect(res.headers["content-type"]).toContain("text/html");
    expect(res.text).toContain("Continue with OIDC");
    expect(res.text).toContain('href="./auth/oidc/login"');
    expect(res.text).not.toContain("/api/v1/");
    expect(res.text).not.toContain("/who/assets/");

    await page.goto("/who/");
    await expect(page.getByRole("heading", { name: "Sign in", level: 1 })).toBeVisible();
    const loginLink = page.locator('a[href="./auth/oidc/login"]');
    await expect(loginLink).toBeVisible();
    await expect(loginLink).toContainText(/Continue with OIDC/i);
  });

  test("unauthenticated static assets and admin API endpoints return 401", async () => {
    const assetRes = await rawAppFetch("GET", "/who/assets/nonexistent.js");
    expect(assetRes.status).toBe(401);
    expect(assetRes.headers["cache-control"]).toBe("no-store");

    const apiRes = await rawAppFetch("GET", "/who/api/v1/records");
    expect(apiRes.status).toBe(401);
    expect(apiRes.headers["cache-control"]).toBe("no-store");

    const statusRes = await rawAppFetch("GET", "/who/auth/status");
    expect(statusRes.status).toBe(200);
    expect(statusRes.data).toEqual({
      oidcEnabled: true,
      authenticated: false,
      user: null,
    });
  });

  test("authenticated admin API enforces X-Who-CSRF and rejects Sec-Fetch-Site: cross-site", async () => {
    const recordsRes = await apiFetch("GET", "/records");
    expect(recordsRes.status).toBe(200);

    const missingPostCsrf = await rawAppFetch("POST", "/who/api/v1/records", {
      useAdminAuth: true,
      body: { iam: "e2e-csrf-blocked", ip: "198.51.100.1" },
    });
    expect(missingPostCsrf.status).toBe(403);

    const missingExportCsrf = await rawAppFetch("GET", "/who/api/v1/backup/export", {
      useAdminAuth: true,
    });
    expect(missingExportCsrf.status).toBe(403);

    const exportWithCsrf = await rawAppFetch("GET", "/who/api/v1/backup/export", {
      useAdminAuth: true,
      headers: { "X-Who-CSRF": "1" },
    });
    expect(exportWithCsrf.status).toBe(200);
    expect(exportWithCsrf.headers["content-disposition"]).toContain("who-backup.json");
    expect(exportWithCsrf.data).toMatchObject({
      who: expect.any(Array),
      secrets: expect.any(Array),
      ddns: expect.any(Array),
      webhooks: expect.any(Array),
      touch: expect.any(Array),
    });

    const crossSiteRes = await rawAppFetch("GET", "/who/api/v1/records", {
      useAdminAuth: true,
      headers: { "Sec-Fetch-Site": "cross-site" },
    });
    expect(crossSiteRes.status).toBe(403);
  });

  test("denied OIDC user is redirected with access_denied alert and no session cookie", async ({
    browser,
  }) => {
    const freshContext = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
      const freshPage = await freshContext.newPage();
      await loginViaAuthelia(freshPage, DENIED_USER);

      await expect(freshPage).toHaveURL(`${APP_URL}/who/?auth_error=access_denied`);
      await expect(freshPage.locator('a[href="./auth/oidc/login"]')).toBeVisible();
      await expect(freshPage.getByRole("alert")).toContainText(/Access denied/i);

      const cookies = await freshContext.cookies(`${APP_URL}/who/`);
      expect(cookies.some((c) => c.name === "who_session")).toBe(false);
    } finally {
      await freshContext.close();
    }
  });

  test("sign out revokes only the active session and isolates the shared admin session", async ({
    browser,
  }) => {
    const freshContext = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
      const freshPage = await freshContext.newPage();
      await loginViaAuthelia(freshPage, ADMIN_USER);

      await expect(freshPage).toHaveURL(`${APP_URL}/who/#/overview`);
      await expect(
        freshPage.getByRole("heading", { name: "Overview", level: 1 }),
      ).toBeVisible();

      const beforeCookies = await freshContext.cookies(`${APP_URL}/who/`);
      const freshSession = beforeCookies.find((c) => c.name === "who_session");
      expect(freshSession?.value).toBeTruthy();

      const [logoutResponse] = await Promise.all([
        freshPage.waitForResponse(
          (res) =>
            res.url() === `${APP_URL}/who/auth/logout` &&
            res.request().method() === "POST",
        ),
        freshPage
          .locator('aside[aria-label="Main navigation"]')
          .getByRole("button", { name: "Sign out" })
          .click(),
      ]);
      expect(logoutResponse.status()).toBe(200);
      expect(logoutResponse.request().method()).toBe("POST");
      expect(logoutResponse.request().headers()["x-who-csrf"]).toBe("1");
      expect(logoutResponse.headers()["content-type"]).toContain("application/json");

      await expect(freshPage).toHaveURL(`${APP_URL}/who/`);
      await expect(freshPage.locator('a[href="./auth/oidc/login"]')).toBeVisible();
      await expect(freshPage.getByRole("alert")).toHaveCount(0);

      const postLogoutHtml = await freshPage.content();
      expect(postLogoutHtml).not.toContain("/who/assets/");
      expect(postLogoutHtml).not.toContain("/api/v1/");

      const afterCookies = await freshContext.cookies(`${APP_URL}/who/`);
      expect(afterCookies.some((c) => c.name === "who_session")).toBe(false);

      const revokedAssetRes = await rawAppFetch("GET", "/who/assets/nonexistent.js", {
        cookieHeader: `who_session=${freshSession.value}`,
      });
      expect(revokedAssetRes.status).toBe(401);

      const revokedRes = await rawAppFetch("GET", "/who/api/v1/records", {
        cookieHeader: `who_session=${freshSession.value}`,
      });
      expect(revokedRes.status).toBe(401);

      const sharedSessionRes = await apiFetch("GET", "/records");
      expect(sharedSessionRes.status).toBe(200);
    } finally {
      await freshContext.close();
    }
  });
});
