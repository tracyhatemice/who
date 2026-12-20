import fs from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import { ADMIN_USER, APP_URL, TOUCH_HOST_DIR, apiFetch, rawAppFetch } from "./helpers.mjs";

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

const STRESS_HOST_IAM = "e2e-long-prod-ap-northeast-1-edge-wireguard-gw-01";
const STRESS_ALIAS_IAM = "e2e-long-all-production-ingress-edge-nodes-dual";
const STRESS_IPV6_A = "2001:db8:85a3:1111:2222:8a2e:370:7334";
const STRESS_IPV6_B = "2001:db8:85a3:1111:2222:8a2e:370:7335";
const STRESS_SECRET_NAME = "e2e-long-aws-route53-production-automation-key";
const STRESS_DDNS_DOMAIN =
  "edge-gateway-primary.ap-northeast-1.prod.internal.example";
const STRESS_HOOK_URL =
  "http://mock-sink:9999/hook/fail?channel=ops-alerts&env=production-very-long-webhook-path";
const STRESS_TOUCH_PATH =
  "/touch/e2e-production-wireguard-peers-dualstack-mirror.json";
const STRESS_TOUCH_FILE = "e2e-production-wireguard-peers-dualstack-mirror.json";

const STRESS_VIEWPORTS = [
  { name: "390", width: 390, height: 844 },
  { name: "768", width: 768, height: 900 },
  { name: "1024", width: 1024, height: 800 },
  { name: "1280", width: 1280, height: 800 },
];

const STRESS_TABLE_VIEWS = [
  { id: "records", hash: "records", heading: "Records", regionSel: ".who-table-region", hasTimeCol: true },
  { id: "ddns", hash: "ddns", heading: "DDNS", regionSel: ".who-table-region", hasTimeCol: false },
  { id: "webhooks", hash: "webhooks", heading: "Webhooks", regionSel: ".who-table-region", hasTimeCol: false },
  { id: "touch", hash: "touch", heading: "Touch Files", regionSel: ".who-table-region", hasTimeCol: false },
  { id: "access", hash: "access", heading: "Access Log", regionSel: ".who-table-region", hasTimeCol: true },
  { id: "history", hash: "history", heading: "IP History", regionSel: ".who-table-region", hasTimeCol: true },
  { id: "deliveries", hash: "deliveries", heading: "Delivery Log", regionSel: ".who-table-region", hasTimeCol: true },
  { id: "audit", hash: "audit", heading: "Audit Log", regionSel: ".who-table-region", hasTimeCol: true },
  {
    id: "settings-secrets",
    hash: "settings/secrets",
    heading: "Settings",
    regionSel: "#settings-secrets .who-table-region",
    hasTimeCol: false,
  },
];

async function cleanupStressFixtures() {
  const existingDdns = await apiFetch("GET", "/ddns");
  if (existingDdns.ok) {
    for (const r of existingDdns.data?.items ?? []) {
      if (r.domain === STRESS_DDNS_DOMAIN || r.iam === STRESS_HOST_IAM) {
        await apiFetch("DELETE", `/ddns/${r.id}`);
      }
    }
  }
  const existingHooks = await apiFetch("GET", "/webhooks");
  if (existingHooks.ok) {
    for (const h of existingHooks.data?.items ?? []) {
      if (h.url === STRESS_HOOK_URL || h.iam === STRESS_HOST_IAM) {
        await apiFetch("DELETE", `/webhooks/${h.id}`);
      }
    }
  }
  const existingTouch = await apiFetch("GET", "/touch");
  if (existingTouch.ok) {
    for (const t of existingTouch.data?.items ?? []) {
      if (t.path === STRESS_TOUCH_PATH || t.iam === STRESS_ALIAS_IAM) {
        await apiFetch("DELETE", `/touch/${t.id}`);
      }
    }
  }
  await fs.promises.rm(path.join(TOUCH_HOST_DIR, STRESS_TOUCH_FILE), { force: true });

  const existingSecrets = await apiFetch("GET", "/secrets");
  if (existingSecrets.ok) {
    for (const s of existingSecrets.data?.items ?? []) {
      if (s.name === STRESS_SECRET_NAME) {
        await apiFetch("DELETE", `/secrets/${s.id}`);
      }
    }
  }

  await apiFetch("DELETE", `/records/${encodeURIComponent(STRESS_ALIAS_IAM)}`);
  await apiFetch("DELETE", `/records/${encodeURIComponent(STRESS_HOST_IAM)}`);
}

test.describe("Responsive Tabular Views & Detail Drawers across Viewports", () => {
  let stressSecretId = null;
  let stressDdnsId = null;
  let stressHookId = null;
  let stressTouchId = null;

  test.beforeAll(async () => {
    await cleanupStressFixtures();

    const hostRes = await apiFetch("POST", "/records", {
      body: {
        iam: STRESS_HOST_IAM,
        isAlias: false,
        ip: STRESS_IPV6_A,
      },
    });
    expect(hostRes.status).toBe(201);

    const aliasRes = await apiFetch("POST", "/records", {
      body: {
        iam: STRESS_ALIAS_IAM,
        isAlias: true,
        alias: [STRESS_HOST_IAM],
      },
    });
    expect(aliasRes.status).toBe(201);

    const secRes = await apiFetch("POST", "/secrets", {
      body: {
        name: STRESS_SECRET_NAME,
        provider: "route53",
        credentials: {
          access_key: "AKIAIOSFODNN7EXAMPLE",
          secret_key: "e2e-long-secret-key-0123456789abcdef",
        },
      },
    });
    expect(secRes.status).toBe(201);
    stressSecretId = secRes.data?.id ?? null;
    expect(stressSecretId).toBeTruthy();

    const ddnsRes = await apiFetch("POST", "/ddns", {
      body: {
        iam: STRESS_HOST_IAM,
        provider: "route53",
        secretId: stressSecretId,
        domain: STRESS_DDNS_DOMAIN,
        ipVersion: "",
        zoneId: "FAILZONE",
        ttl: 86400,
        enabled: true,
      },
    });
    expect(ddnsRes.status).toBe(201);
    stressDdnsId = ddnsRes.data?.id ?? null;
    expect(stressDdnsId).toBeTruthy();

    // Sync DDNS against FAILZONE to record a long error string
    const ddnsTestRes = await apiFetch("POST", `/ddns/${stressDdnsId}/test`, {
      body: { ip: STRESS_IPV6_A },
    });
    expect([200, 400, 502]).toContain(ddnsTestRes.status);

    const hookRes = await apiFetch("POST", "/webhooks", {
      body: {
        iam: STRESS_HOST_IAM,
        url: STRESS_HOOK_URL,
        method: "POST",
        headers: { "X-E2E-Source": "responsive-stress" },
        enabled: true,
      },
    });
    expect(hookRes.status).toBe(201);
    stressHookId = hookRes.data?.id ?? null;
    expect(stressHookId).toBeTruthy();

    // Test webhook against /hook/fail to record a failing delivery
    const hookTestRes = await apiFetch("POST", `/webhooks/${stressHookId}/test`, {
      body: { ip: STRESS_IPV6_A },
    });
    expect([200, 500, 502]).toContain(hookTestRes.status);

    const touchRes = await apiFetch("POST", "/touch", {
      body: {
        iam: STRESS_ALIAS_IAM,
        path: STRESS_TOUCH_PATH,
        enabled: true,
      },
    });
    expect(touchRes.status).toBe(201);
    stressTouchId = touchRes.data?.id ?? null;
    expect(stressTouchId).toBeTruthy();

    const writeRes = await apiFetch("POST", `/touch/${stressTouchId}/write`);
    expect(writeRes.status).toBe(200);

    // Seed public /iam & /whois traffic with long IAM + IPv6
    const iamHit = await rawAppFetch("GET", `/iam/${STRESS_HOST_IAM}/${STRESS_IPV6_B}`, {
      headers: { "User-Agent": "who-e2e-responsive/1.0" },
    });
    expect(iamHit.status).toBe(200);
    const whoisHit = await rawAppFetch("GET", `/whois/${STRESS_ALIAS_IAM}`, {
      headers: { "User-Agent": "who-e2e-responsive/1.0" },
    });
    expect(whoisHit.status).toBe(200);

    await expect
      .poll(
        async () => {
          const logs = await apiFetch("GET", `/access-logs?range=1h&iam=${encodeURIComponent(STRESS_HOST_IAM)}&pageSize=1`);
          return logs.data?.total ?? 0;
        },
        { timeout: 10_000, intervals: [150] },
      )
      .toBeGreaterThanOrEqual(1);
  });

  test.afterAll(async () => {
    await cleanupStressFixtures();
  });

  test("keeps all 9 tabular views compact with zero overflow across 390/768/1024/1280px", async ({
    page,
  }) => {
    test.setTimeout(60_000);
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    for (const vp of STRESS_VIEWPORTS) {
      await page.setViewportSize({ width: vp.width, height: vp.height });

      for (const view of STRESS_TABLE_VIEWS) {
        await page.goto(`/who/#/${view.hash}`);
        await expect(page.locator("#main header h1")).toHaveText(view.heading);
        await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
        const region = page.locator(view.regionSel).first();
        await expect(region).toBeVisible();
        if (view.id === "settings-secrets") {
          await region.scrollIntoViewIfNeeded();
        }
        await expect(region.locator("tbody tr").first()).toBeVisible();

        const metrics = await region.evaluate((regionEl) => {
          const rows = [...regionEl.querySelectorAll("tbody tr")];
          const maxRowHeight = Math.max(
            0,
            ...rows.map((r) => Math.round(r.getBoundingClientRect().height)),
          );
          const clippedTimeCells = [];
          let visibleTimeCellCount = 0;
          for (const td of regionEl.querySelectorAll("td.who-col-time")) {
            if (getComputedStyle(td).display === "none") continue;
            visibleTimeCellCount++;
            if (td.scrollWidth > td.clientWidth + 1) {
              clippedTimeCells.push({
                scrollW: Math.round(td.scrollWidth),
                clientW: Math.round(td.clientWidth),
              });
            }
          }
          return {
            docScrollWidth: document.documentElement.scrollWidth,
            innerWidth: window.innerWidth,
            regionScrollWidth: Math.round(regionEl.scrollWidth),
            regionClientWidth: Math.round(regionEl.clientWidth),
            rowCount: rows.length,
            maxRowHeight,
            visibleTimeCellCount,
            clippedTimeCells,
          };
        });

        expect(
          metrics.docScrollWidth,
          `doc overflow on ${view.id} @ ${vp.name}px`,
        ).toBeLessThanOrEqual(metrics.innerWidth + 1);
        expect(
          metrics.regionScrollWidth,
          `table region overflow on ${view.id} @ ${vp.name}px`,
        ).toBeLessThanOrEqual(metrics.regionClientWidth + 1);
        expect(
          metrics.maxRowHeight,
          `row height on ${view.id} @ ${vp.name}px`,
        ).toBeLessThanOrEqual(88);
        if (view.hasTimeCol && (vp.width === 1024 || vp.width === 1280)) {
          expect(
            metrics.visibleTimeCellCount,
            `expected visible td.who-col-time cells on ${view.id} @ ${vp.name}px`,
          ).toBeGreaterThan(0);
          expect(
            metrics.clippedTimeCells,
            `clipped time cells on ${view.id} @ ${vp.name}px`,
          ).toEqual([]);
        }
      }
    }

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("verifies narrow-slot visibility, all 5 new drawers, and control isolation at 390px and 1280px", async ({
    page,
  }) => {
    test.setTimeout(60_000);
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    async function assertOpenDrawerFits390(expectedTexts) {
      const openDrawer = page.locator("dialog.who-drawer[open]");
      await expect(openDrawer).toHaveCount(1);
      await expect(openDrawer).toBeVisible();
      for (const text of expectedTexts) {
        await expect(openDrawer).toContainText(text);
      }
      // Wait for the 240ms slide-in transition to settle before measuring geometry
      await expect
        .poll(
          async () =>
            await openDrawer.evaluate((dlg) => {
              const rect = dlg.getBoundingClientRect();
              return Math.abs(rect.right - window.innerWidth) <= 1;
            }),
          { timeout: 3000, intervals: [50] },
        )
        .toBe(true);

      const box = await openDrawer.evaluate((dlg) => {
        const h1 = dlg.querySelector("h1");
        const closeBtn = dlg.querySelector('button[aria-label="Close drawer"]');
        return {
          h1Width: Math.round(h1?.getBoundingClientRect().width ?? 0),
          closeRight: Math.round(closeBtn?.getBoundingClientRect().right ?? 0),
          innerWidth: window.innerWidth,
        };
      });
      expect(box.closeRight).toBeLessThanOrEqual(box.innerWidth);
      expect(box.h1Width).toBeGreaterThanOrEqual(80);
      return openDrawer;
    }

    // 1. Narrow viewport (390x844) checks
    await page.setViewportSize({ width: 390, height: 844 });

    // AccessLog: Client IP visible, IAM hidden
    await page.goto("/who/#/access");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const accessRow = page.locator("tbody tr").first();
    await expect(accessRow).toBeVisible();
    await expect(accessRow.locator('td[data-col="Client IP"]')).toBeVisible();
    await expect(accessRow.locator('td[data-col="IAM"]')).toBeHidden();

    // IPHistory: Source visible
    await page.goto("/who/#/history");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const historyRow = page.locator("tbody tr").first();
    await expect(historyRow).toBeVisible();
    await expect(historyRow.locator('td[data-col="Source"]')).toBeVisible();

    // AuditLog -> AuditDrawer (assert row-specific full target, actor email, and exact timestamps)
    await page.goto("/who/#/audit");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const auditRow = page.locator("tbody tr", { hasText: STRESS_DDNS_DOMAIN }).first();
    await expect(auditRow).toBeVisible();
    await auditRow.click();
    const auditDrawer = await assertOpenDrawerFits390([
      STRESS_DDNS_DOMAIN,
      ADMIN_USER.email,
      "UTC (ISO 8601)",
      "Local Time",
    ]);
    await auditDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    // DDNS -> ActionMenu isolation + DDNSDrawer + live Enable toggle
    await page.goto("/who/#/ddns");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const ddnsRow = page.locator("tbody tr", { hasText: STRESS_DDNS_DOMAIN }).first();
    await expect(ddnsRow).toBeVisible();

    const narrowMenuBtn = ddnsRow.getByRole("button", {
      name: `Actions for ${STRESS_DDNS_DOMAIN}`,
    });
    await narrowMenuBtn.click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);
    await page.keyboard.press("Escape");

    await ddnsRow.locator("th").click();
    const ddnsDrawer = await assertOpenDrawerFits390([
      STRESS_DDNS_DOMAIN,
      STRESS_HOST_IAM,
      "NoSuchHostedZone",
    ]);
    const drawerSwitch = ddnsDrawer.getByRole("switch", {
      name: `Toggle DDNS rule for ${STRESS_DDNS_DOMAIN}`,
    });
    await expect(drawerSwitch).toHaveAttribute("aria-checked", "true");
    await expect(ddnsDrawer).toContainText("Enabled");
    await Promise.all([
      page.waitForResponse(
        (res) => res.request().method() === "PUT" && res.url().includes(`/api/v1/ddns/${stressDdnsId}`),
      ),
      drawerSwitch.click(),
    ]);
    await expect(drawerSwitch).toHaveAttribute("aria-checked", "false");
    await expect(ddnsDrawer).toContainText("Paused");
    // Close and reopen to prove state comes from live reactive rules list, not Switch local toggle
    await ddnsDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);
    await ddnsRow.locator("th").click();
    const reopenedDdnsDrawer = await assertOpenDrawerFits390([STRESS_DDNS_DOMAIN, "Paused"]);
    const reopenedSwitch = reopenedDdnsDrawer.getByRole("switch", {
      name: `Toggle DDNS rule for ${STRESS_DDNS_DOMAIN}`,
    });
    await expect(reopenedSwitch).toHaveAttribute("aria-checked", "false");
    await Promise.all([
      page.waitForResponse(
        (res) => res.request().method() === "PUT" && res.url().includes(`/api/v1/ddns/${stressDdnsId}`),
      ),
      reopenedSwitch.click(),
    ]);
    await expect(reopenedSwitch).toHaveAttribute("aria-checked", "true");
    await expect(reopenedDdnsDrawer).toContainText("Enabled");
    await reopenedDdnsDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    // Webhooks -> WebhookDrawer
    await page.goto("/who/#/webhooks");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const hookRow = page.locator("tbody tr", { hasText: STRESS_HOOK_URL }).first();
    await expect(hookRow).toBeVisible();
    await hookRow.locator("th").click();
    const hookDrawer = await assertOpenDrawerFits390([
      STRESS_HOOK_URL,
      STRESS_HOST_IAM,
      "X-E2E-Source",
    ]);
    await hookDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    // Touch -> TouchDrawer
    await page.goto("/who/#/touch");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const touchRow = page.locator("tbody tr", { hasText: STRESS_TOUCH_PATH }).first();
    await expect(touchRow).toBeVisible();
    await touchRow.locator("th").click();
    const touchDrawer = await assertOpenDrawerFits390([
      STRESS_TOUCH_PATH,
      STRESS_ALIAS_IAM,
      STRESS_IPV6_B,
    ]);
    await touchDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    // Settings -> Provider Secrets -> SecretDrawer
    await page.goto("/who/#/settings/secrets");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const secRow = page
      .locator("#settings-secrets tbody tr", { hasText: STRESS_SECRET_NAME })
      .first();
    await secRow.scrollIntoViewIfNeeded();
    await expect(secRow).toBeVisible();
    await secRow.locator("th").click();
    const secDrawer = await assertOpenDrawerFits390([
      STRESS_SECRET_NAME,
      "AKIAIOSFODNN7EXAMPLE",
      "Configured (••••••••)",
    ]);
    await secDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    // 2. Medium viewport (1024x800): verify .who-col-wide hiding on AccessLog & IPHistory
    await page.setViewportSize({ width: 1024, height: 800 });
    await page.goto("/who/#/access");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    await expect(page.locator("tbody tr").first().locator('td[data-col="Client IP"]')).toBeHidden();
    await expect(page.locator("tbody tr").first().locator('td[data-col="IAM"]')).toBeVisible();

    await page.goto("/who/#/history");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    await expect(page.locator("tbody tr").first().locator('td[data-col="Source"]')).toBeHidden();

    // 3. Wide viewport (1280x800) control isolation on DDNS
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/who/#/ddns");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const wideDdnsRow = page.locator("tbody tr", { hasText: STRESS_DDNS_DOMAIN }).first();
    await expect(wideDdnsRow).toBeVisible();

    // Trailing CopyText icon button does NOT open DDNSDrawer
    await wideDdnsRow
      .getByRole("button", { name: `Copy domain: ${STRESS_DDNS_DOMAIN}`, exact: true })
      .click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    // Inline Switch does NOT open DDNSDrawer
    const wideSwitch = wideDdnsRow.getByRole("switch", {
      name: `DDNS rule for ${STRESS_DDNS_DOMAIN}`,
    });
    await Promise.all([
      page.waitForResponse(
        (res) => res.request().method() === "PUT" && res.url().includes(`/api/v1/ddns/${stressDdnsId}`),
      ),
      wideSwitch.click(),
    ]);
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);
    await Promise.all([
      page.waitForResponse(
        (res) => res.request().method() === "PUT" && res.url().includes(`/api/v1/ddns/${stressDdnsId}`),
      ),
      wideSwitch.click(),
    ]);

    // Desktop IAM pill opens RecordDrawer (NOT DDNSDrawer)
    await wideDdnsRow.getByRole("button", { name: STRESS_HOST_IAM, exact: true }).click();
    const recDrawer = page.locator("dialog.who-drawer[open]");
    await expect(recDrawer).toHaveCount(1);
    await expect(recDrawer.getByRole("heading", { name: STRESS_HOST_IAM, level: 1 })).toBeVisible();
    await recDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    // 4. Exact breakpoint boundaries: 360px phone, 639/640px & 919/920px container transitions
    await page.setViewportSize({ width: 360, height: 800 });
    await page.goto("/who/#/ddns");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const phoneDdnsRow = page.locator("tbody tr", { hasText: STRESS_DDNS_DOMAIN }).first();
    await expect(phoneDdnsRow).toBeVisible();
    const phoneDocOv = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(phoneDocOv).toBeLessThanOrEqual(1);
    await phoneDdnsRow.locator("th").click();
    const phoneDrawer = await assertOpenDrawerFits390([STRESS_DDNS_DOMAIN, STRESS_HOST_IAM]);
    await phoneDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    // AccessLog exact 639/640px (Narrow <-> Medium) and 919/920px (Medium <-> Wide) container bounds
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/who/#/access");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const accessRegion = page.locator(".who-table-region").first();
    await expect(accessRegion.locator("tbody tr").first()).toBeVisible();
    const accessChromeDelta = await accessRegion.evaluate(
      (el) => Math.round(window.innerWidth - el.clientWidth),
    );

    // 639px container -> Narrow (thead hidden, Client IP shown)
    await page.setViewportSize({ width: 639 + accessChromeDelta, height: 800 });
    await expect(accessRegion.locator("thead")).toBeHidden();
    await expect(accessRegion.locator("tbody tr").first().locator('td[data-col="Client IP"]')).toBeVisible();

    // 640px container -> Medium (thead visible, Client IP hidden, zero overflow)
    await page.setViewportSize({ width: 640 + accessChromeDelta, height: 800 });
    await expect(accessRegion.locator("thead")).toBeVisible();
    await expect(accessRegion.locator("tbody tr").first().locator('td[data-col="Client IP"]')).toBeHidden();
    const ov640 = await accessRegion.evaluate((el) => Math.round(el.scrollWidth - el.clientWidth));
    expect(ov640).toBeLessThanOrEqual(1);

    // 919px container -> Medium (Client IP hidden)
    await page.setViewportSize({ width: 919 + accessChromeDelta, height: 800 });
    await expect(accessRegion.locator("tbody tr").first().locator('td[data-col="Client IP"]')).toBeHidden();

    // 920px container -> Wide (Client IP visible, zero overflow)
    await page.setViewportSize({ width: 920 + accessChromeDelta, height: 800 });
    await expect(accessRegion.locator("tbody tr").first().locator('td[data-col="Client IP"]')).toBeVisible();
    const ov920 = await accessRegion.evaluate((el) => Math.round(el.scrollWidth - el.clientWidth));
    expect(ov920).toBeLessThanOrEqual(1);

    // Settings -> Provider Secrets exact 639/640px compact threshold
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/who/#/settings/secrets");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
    const secRegion = page.locator("#settings-secrets .who-table-region").first();
    await secRegion.scrollIntoViewIfNeeded();
    await expect(secRegion.locator("tbody tr").first()).toBeVisible();
    const secChromeDelta = await secRegion.evaluate(
      (el) => Math.round(window.innerWidth - el.clientWidth),
    );

    await page.setViewportSize({ width: 639 + secChromeDelta, height: 800 });
    await expect(secRegion.locator("thead")).toBeHidden();

    await page.setViewportSize({ width: 640 + secChromeDelta, height: 800 });
    await expect(secRegion.locator("thead")).toBeVisible();
    await expect(
      secRegion.locator("tbody tr", { hasText: STRESS_SECRET_NAME }).first().locator('td[data-col="Used By"]'),
    ).toBeVisible();
    const secOv640 = await secRegion.evaluate((el) => Math.round(el.scrollWidth - el.clientWidth));
    expect(secOv640).toBeLessThanOrEqual(1);

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("keeps Overview cards and lower lists compact with zero overflow across 360-1280px and opens RecordDrawer/DeliveryDrawer", async ({
    page,
  }) => {
    test.setTimeout(60_000);
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    const overviewViewports = [
      { name: "360", width: 360, height: 800 },
      ...STRESS_VIEWPORTS,
    ];

    for (const vp of overviewViewports) {
      await page.setViewportSize({ width: vp.width, height: vp.height });
      await page.goto("/who/#/overview");
      await expect(page.locator("#main header h1")).toHaveText("Overview");
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
      await expect(page.locator('section[aria-label="Key metrics"]')).toBeVisible();

      const transitionsSection = page.locator("section", {
        has: page.getByRole("heading", { name: "Recent IP Transitions", level: 2 }),
      });
      const failuresSection = page.locator("section", {
        has: page.getByRole("heading", { name: "Recent Delivery Failures", level: 2 }),
      });
      await expect(transitionsSection.locator("ul > li").first()).toBeVisible();
      await expect(failuresSection.locator("ul > li").first()).toBeVisible();

      const metrics = await page.evaluate(() => {
        const main = document.getElementById("main");
        const sections = [...document.querySelectorAll("#main section")];
        const overflowedSections = sections
          .filter((sec) => sec.scrollWidth > sec.clientWidth + 1)
          .map((sec) => sec.getAttribute("aria-label") || sec.querySelector("h2")?.textContent?.trim());

        const stripHeading = [...document.querySelectorAll("#main h2")].find((h) =>
          h.textContent?.includes("24-Hour Request Strip"),
        );
        const stripHeadingH = Math.round(stripHeading?.getBoundingClientRect().height ?? 0);

        const transitionsSec = [...sections].find((s) =>
          s.querySelector("h2")?.textContent?.includes("Recent IP Transitions"),
        );
        const failuresSec = [...sections].find((s) =>
          s.querySelector("h2")?.textContent?.includes("Recent Delivery Failures"),
        );
        const maxTransitionH = Math.max(
          0,
          ...[...(transitionsSec?.querySelectorAll("ul > li") ?? [])].map((li) =>
            Math.round(li.getBoundingClientRect().height),
          ),
        );
        const maxFailureH = Math.max(
          0,
          ...[...(failuresSec?.querySelectorAll("ul > li") ?? [])].map((li) =>
            Math.round(li.getBoundingClientRect().height),
          ),
        );

        return {
          docScrollWidth: document.documentElement.scrollWidth,
          innerWidth: window.innerWidth,
          mainOverflow: Math.round((main?.scrollWidth ?? 0) - (main?.clientWidth ?? 0)),
          overflowedSections,
          stripHeadingH,
          maxTransitionH,
          maxFailureH,
        };
      });

      expect(metrics.docScrollWidth, `Overview doc overflow @ ${vp.name}px`).toBeLessThanOrEqual(
        metrics.innerWidth + 1,
      );
      expect(metrics.mainOverflow, `Overview #main overflow @ ${vp.name}px`).toBeLessThanOrEqual(1);
      expect(metrics.overflowedSections, `Overview card overflow @ ${vp.name}px`).toEqual([]);
      expect(metrics.stripHeadingH, `24-Hour Request Strip heading height @ ${vp.name}px`).toBeLessThanOrEqual(32);
      expect(metrics.maxTransitionH, `Recent IP Transitions row height @ ${vp.name}px`).toBeLessThanOrEqual(84);
      expect(metrics.maxFailureH, `Recent Delivery Failures row height @ ${vp.name}px`).toBeLessThanOrEqual(104);
    }

    // At 390px, verify clicking Recent IP Transitions opens RecordDrawer and Recent Delivery Failures opens DeliveryDrawer
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/who/#/overview");
    await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);

    const transitionsSection = page.locator("section", {
      has: page.getByRole("heading", { name: "Recent IP Transitions", level: 2 }),
    });
    const transitionBtn = transitionsSection
      .locator("ul > li button", { hasText: STRESS_HOST_IAM })
      .first();
    await transitionBtn.scrollIntoViewIfNeeded();
    await transitionBtn.click();

    const recordDrawer = page.locator("dialog.who-drawer[open]");
    await expect(recordDrawer).toHaveCount(1);
    await expect(recordDrawer).toContainText(STRESS_HOST_IAM);
    await expect(recordDrawer).toContainText(STRESS_IPV6_B);
    await recordDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    const failuresSection = page.locator("section", {
      has: page.getByRole("heading", { name: "Recent Delivery Failures", level: 2 }),
    });
    const failureBtn = failuresSection
      .locator("ul > li button", { hasText: STRESS_HOOK_URL })
      .first();
    await failureBtn.scrollIntoViewIfNeeded();
    await failureBtn.click();

    const deliveryDrawer = page.locator("dialog.who-drawer[open]");
    await expect(deliveryDrawer).toHaveCount(1);
    await expect(deliveryDrawer).toContainText(STRESS_HOOK_URL);
    await expect(deliveryDrawer).toContainText(STRESS_HOST_IAM);
    await expect(deliveryDrawer).toContainText("simulated webhook failure");
    await expect
      .poll(
        async () =>
          await deliveryDrawer.evaluate((dlg) => {
            const rect = dlg.getBoundingClientRect();
            return Math.abs(rect.right - window.innerWidth) <= 1;
          }),
        { timeout: 3000, intervals: [50] },
      )
      .toBe(true);
    const drawerBox = await deliveryDrawer.evaluate((dlg) => ({
      h1Width: Math.round(dlg.querySelector("h1")?.getBoundingClientRect().width ?? 0),
      closeRight: Math.round(
        dlg.querySelector('button[aria-label="Close drawer"]')?.getBoundingClientRect().right ?? 0,
      ),
      innerWidth: window.innerWidth,
    }));
    expect(drawerBox.closeRight).toBeLessThanOrEqual(drawerBox.innerWidth);
    expect(drawerBox.h1Width).toBeGreaterThanOrEqual(80);

    // Jump from DeliveryDrawer to RecordDrawer via header Record History button
    await deliveryDrawer.getByRole("button", { name: /Record History/i }).click();
    const jumpedRecordDrawer = page.locator("dialog.who-drawer[open]");
    await expect(jumpedRecordDrawer).toHaveCount(1);
    await expect(
      jumpedRecordDrawer.getByRole("heading", { name: STRESS_HOST_IAM, level: 1 }),
    ).toBeVisible();
    await jumpedRecordDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });
});
