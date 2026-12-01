import fs from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import { APP_URL, TOUCH_HOST_DIR, apiFetch, rawAppFetch } from "./helpers.mjs";

const MOBILE_RECORDS = Array.from(
  { length: 25 },
  (_, idx) => `e2e-mob-${String(idx + 1).padStart(2, "0")}`,
);
const MOBILE_TOUCH_PATH = "/touch/e2e-mobile.json";
const MOBILE_TOUCH_FILE = "e2e-mobile.json";
let mobileTouchId = null;

const OVERFLOW_VIEWS = [
  {
    id: "overview",
    heading: "Overview",
    waitReady: async (page) => {
      await expect(page.locator('section[aria-label="Key metrics"]')).toBeVisible();
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    },
  },
  {
    id: "records",
    heading: "Records",
    waitReady: async (page) => {
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
      await expect(page.locator("tbody tr").first()).toBeVisible();
    },
  },
  {
    id: "access",
    heading: "Access Log",
    waitReady: async (page) => {
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
      await expect(page.locator("tbody tr").first()).toBeVisible();
    },
  },
  {
    id: "history",
    heading: "IP History",
    waitReady: async (page) => {
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
      await expect(page.locator("tbody tr").first()).toBeVisible();
    },
  },
  {
    id: "deliveries",
    heading: "Delivery Log",
    waitReady: async (page) => {
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
      await expect(page.locator("tbody tr").first()).toBeVisible();
    },
  },
  {
    id: "audit",
    heading: "Audit Log",
    waitReady: async (page) => {
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
      await expect(page.locator("tbody tr").first()).toBeVisible();
    },
  },
  {
    id: "settings",
    heading: "Settings",
    waitReady: async (page) => {
      await expect(page.locator("#settings-backup")).toBeVisible();
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    },
  },
];

function attachErrorCollector(page) {
  const pageErrors = [];
  const consoleErrors = [];
  page.on("pageerror", (err) => {
    pageErrors.push(err?.message || String(err));
  });
  page.on("console", (msg) => {
    if (msg.type() === "error") {
      consoleErrors.push(msg.text());
    }
  });
  return { pageErrors, consoleErrors };
}

async function measureMainAndHeader(page, scrollTarget) {
  return await page.evaluate(async (targetTop) => {
    const main = document.getElementById("main");
    const header = main?.querySelector("header");
    if (!main || !header) {
      return null;
    }

    if (typeof targetTop === "number") {
      main.scrollTop = targetTop;
      await new Promise((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(resolve)),
      );
    }

    const rect = header.getBoundingClientRect();
    return {
      scrollHeight: main.scrollHeight,
      clientHeight: main.clientHeight,
      scrollTop: main.scrollTop,
      headerHeight: rect.height,
      headerTop: rect.top,
      docScrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    };
  }, scrollTarget);
}

test.describe("Mobile Viewport Layout, Sticky Header & Navigation Drawer (390x844)", () => {
  test.beforeAll(async () => {
    const existingTouch = await apiFetch("GET", "/touch");
    if (existingTouch.ok) {
      for (const item of existingTouch.data?.items ?? []) {
        if (item.iam === MOBILE_RECORDS[0] || item.path === MOBILE_TOUCH_PATH) {
          const del = await apiFetch("DELETE", `/touch/${item.id}`);
          expect([200, 204, 404]).toContain(del.status);
        }
      }
    }
    for (const iam of MOBILE_RECORDS) {
      await apiFetch("DELETE", `/records/${encodeURIComponent(iam)}`);
    }

    const beforeAccessRes = await apiFetch("GET", "/access-logs?range=1h&pageSize=1");
    expect(beforeAccessRes.status).toBe(200);
    const beforeAccessTotal = beforeAccessRes.data?.total ?? 0;

    for (let i = 0; i < MOBILE_RECORDS.length; i++) {
      const iam = MOBILE_RECORDS[i];
      const res = await apiFetch("POST", "/records", {
        body: {
          iam,
          isAlias: false,
          ip: `198.51.100.${101 + i}`,
        },
      });
      expect(res.status).toBe(201);
    }

    const touchRes = await apiFetch("POST", "/touch", {
      body: { iam: MOBILE_RECORDS[0], path: MOBILE_TOUCH_PATH },
    });
    expect(touchRes.status).toBe(201);
    mobileTouchId = touchRes.data?.id ?? null;
    expect(mobileTouchId).toBeTruthy();

    for (let i = 0; i < 10; i++) {
      const writeRes = await apiFetch("POST", `/touch/${mobileTouchId}/write`);
      expect(writeRes.status).toBe(200);
    }

    const headers = { "User-Agent": "who-e2e-mobile/1.0" };
    for (let i = 0; i < 10; i++) {
      const res = await rawAppFetch("GET", "/whoami", { headers });
      expect(res.status).toBe(200);
    }
    for (let i = 0; i < 10; i++) {
      const iam = MOBILE_RECORDS[i];
      const res = await rawAppFetch("GET", `/iam/${iam}/198.51.100.${201 + i}`, {
        headers,
      });
      expect(res.status).toBe(200);
    }
    for (let i = 0; i < 10; i++) {
      const iam = MOBILE_RECORDS[i];
      const res = await rawAppFetch("GET", `/whois/${iam}`, { headers });
      expect(res.status).toBe(200);
    }

    await expect
      .poll(
        async () => {
          const all = await apiFetch("GET", "/access-logs?range=1h&pageSize=1");
          return all.data?.total ?? 0;
        },
        { timeout: 10_000, intervals: [150] },
      )
      .toBeGreaterThanOrEqual(beforeAccessTotal + 30);

    const historyCheck = await apiFetch("GET", "/ip-history?pageSize=1");
    expect(historyCheck.status).toBe(200);
    expect(historyCheck.data?.total ?? 0).toBeGreaterThanOrEqual(10);

    const deliveryCheck = await apiFetch("GET", "/delivery-logs?pageSize=1");
    expect(deliveryCheck.status).toBe(200);
    expect(deliveryCheck.data?.total ?? 0).toBeGreaterThanOrEqual(10);

    const auditCheck = await apiFetch("GET", "/audit-logs?pageSize=1");
    expect(auditCheck.status).toBe(200);
    expect(auditCheck.data?.total ?? 0).toBeGreaterThanOrEqual(25);
  });

  test.afterAll(async () => {
    if (mobileTouchId) {
      const del = await apiFetch("DELETE", `/touch/${mobileTouchId}`);
      expect([200, 204, 404]).toContain(del.status);
      mobileTouchId = null;
    }
    await fs.promises.rm(path.join(TOUCH_HOST_DIR, MOBILE_TOUCH_FILE), {
      force: true,
    });
    for (const iam of MOBILE_RECORDS) {
      const res = await apiFetch("DELETE", `/records/${encodeURIComponent(iam)}`);
      expect([200, 204, 404]).toContain(res.status);
    }
  });

  test("keeps 48px sticky header height before/after scroll and zero horizontal overflow across views", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    for (const view of OVERFLOW_VIEWS) {
      await page.goto(`/who/#/${view.id}`);
      await expect(page.locator("#main header h1")).toHaveText(view.heading);
      await view.waitReady(page);
      await page.waitForLoadState("networkidle");

      const before = await measureMainAndHeader(page, 0);
      expect(before, `Missing #main or <header> on #/${view.id}`).not.toBeNull();
      expect(
        before.scrollHeight,
        `Expected #main to overflow 844px viewport on #/${view.id}`,
      ).toBeGreaterThan(before.clientHeight);
      expect(
        before.headerHeight,
        `Initial header height on #/${view.id}`,
      ).toBeGreaterThanOrEqual(47);
      expect(
        before.headerHeight,
        `Initial header height on #/${view.id}`,
      ).toBeLessThanOrEqual(49);
      expect(
        before.headerTop,
        `Initial header top on #/${view.id}`,
      ).toBeGreaterThanOrEqual(-1);
      expect(
        before.headerTop,
        `Initial header top on #/${view.id}`,
      ).toBeLessThanOrEqual(1);
      expect(
        before.docScrollWidth,
        `Initial horizontal overflow on #/${view.id}`,
      ).toBeLessThanOrEqual(before.innerWidth + 1);

      const after = await measureMainAndHeader(page, 400);
      expect(after, `Missing #main or <header> after scroll on #/${view.id}`).not.toBeNull();
      expect(
        after.scrollTop,
        `Expected #main to scroll on #/${view.id}`,
      ).toBeGreaterThan(0);
      expect(
        after.headerHeight,
        `Scrolled header height on #/${view.id}`,
      ).toBeGreaterThanOrEqual(47);
      expect(
        after.headerHeight,
        `Scrolled header height on #/${view.id}`,
      ).toBeLessThanOrEqual(49);
      expect(
        after.headerTop,
        `Sticky header top after scroll on #/${view.id}`,
      ).toBeGreaterThanOrEqual(-1);
      expect(
        after.headerTop,
        `Sticky header top after scroll on #/${view.id}`,
      ).toBeLessThanOrEqual(1);
      expect(
        after.docScrollWidth,
        `Horizontal overflow after scroll on #/${view.id}`,
      ).toBeLessThanOrEqual(after.innerWidth + 1);

      console.log(
        `[mobile-layout] #/${view.id}: scrollHeight=${before.scrollHeight} clientHeight=${before.clientHeight} scrollTop=${after.scrollTop} header0=${before.headerHeight}px header400=${after.headerHeight}px top=${after.headerTop}px docWidth=${after.docScrollWidth}/${after.innerWidth}`,
      );
    }

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("opens mobile navigation drawer via hamburger, navigates to Touch Files, and closes cleanly", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/#/overview");
    await expect(page.locator("#main header h1")).toHaveText("Overview");
    await expect(page.locator('aside[aria-label="Main navigation"]')).toBeHidden();

    const menuButton = page.getByRole("button", { name: "Open navigation menu" });
    await expect(menuButton).toBeVisible();
    await menuButton.click();

    const mobileDrawer = page.locator(
      'dialog.mobile-nav-dialog[aria-label="Main navigation"]',
    );
    await expect(mobileDrawer).toBeVisible();
    await expect(mobileDrawer).toHaveAttribute("open", "");

    await mobileDrawer.getByRole("link", { name: "Touch Files", exact: true }).click();

    await expect(mobileDrawer).toBeHidden();
    await expect(mobileDrawer).not.toHaveAttribute("open", "");
    await expect(page).toHaveURL(`${APP_URL}/who/#/touch`);
    await expect(page.locator("#main header h1")).toHaveText("Touch Files");

    const touchMetrics = await measureMainAndHeader(page, 0);
    expect(touchMetrics).not.toBeNull();
    expect(touchMetrics.headerHeight).toBeGreaterThanOrEqual(47);
    expect(touchMetrics.headerHeight).toBeLessThanOrEqual(49);
    expect(touchMetrics.docScrollWidth).toBeLessThanOrEqual(touchMetrics.innerWidth + 1);

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });
});
