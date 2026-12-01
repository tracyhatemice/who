import fs from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import {
  ADMIN_USER,
  TOUCH_HOST_DIR,
  apiFetch,
  rawAppFetch,
  resetMockSink,
} from "./helpers.mjs";

const LOG_HOST = "e2e-log-host";
const BACKUP_REC = "e2e-backup-rec";
const HISTORY_HOST = "e2e-hist-host";
const DELIVERY_HOST = "e2e-deliv-host";
const DELIVERY_TOUCH_PATH = "/touch/e2e-deliv-log.json";
const DELIVERY_TOUCH_FILE = "e2e-deliv-log.json";
const DELIVERY_FAIL_HOOK_URL = "http://mock-sink:9999/hook/fail";

let originalSettings = {
  accessLogRetentionDays: 30,
  auditLogRetentionDays: 90,
  ipHistoryRetentionDays: 0,
};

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

function toLocalDatetimeInput(ms) {
  const pad2 = (n) => String(n).padStart(2, "0");
  const d = new Date(ms);
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

test.describe("Access Log, IP History, Delivery Log, Audit Log & Settings", () => {
  test.beforeAll(async () => {
    for (const iam of [LOG_HOST, BACKUP_REC, HISTORY_HOST, DELIVERY_HOST]) {
      await apiFetch("DELETE", `/records/${encodeURIComponent(iam)}`);
    }

    const settingsRes = await apiFetch("GET", "/settings");
    if (settingsRes.ok && settingsRes.data) {
      originalSettings = {
        accessLogRetentionDays: settingsRes.data.accessLogRetentionDays ?? 30,
        auditLogRetentionDays: settingsRes.data.auditLogRetentionDays ?? 90,
        ipHistoryRetentionDays: settingsRes.data.ipHistoryRetentionDays ?? 0,
      };
    }

    const createRes = await apiFetch("POST", "/records", {
      body: { iam: LOG_HOST, isAlias: false, ip: "198.51.100.90" },
    });
    expect(createRes.status).toBe(201);

    const updateRes = await apiFetch("PUT", `/records/${LOG_HOST}`, {
      body: { iam: LOG_HOST, isAlias: false, ip: "198.51.100.91" },
    });
    expect(updateRes.status).toBe(200);

    const headers = { "User-Agent": "who-e2e-logs/1.0" };
    for (let i = 0; i < 18; i++) {
      const res = await rawAppFetch("GET", "/whoami", { headers });
      expect(res.status).toBe(200);
    }
    for (let i = 0; i < 6; i++) {
      const ip = `198.51.100.${92 + (i % 2)}`;
      const res = await rawAppFetch("GET", `/iam/${LOG_HOST}/${ip}`, { headers });
      expect(res.status).toBe(200);
    }
    for (let i = 0; i < 6; i++) {
      const res = await rawAppFetch("GET", `/whois/${LOG_HOST}`, { headers });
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
      .toBeGreaterThanOrEqual(30);

    await expect
      .poll(
        async () => {
          const iam = await apiFetch(
            "GET",
            `/access-logs?range=1h&endpoint=iam&iam=${LOG_HOST}&pageSize=1`,
          );
          return iam.data?.total ?? 0;
        },
        { timeout: 10_000, intervals: [150] },
      )
      .toBeGreaterThanOrEqual(6);
  });

  test.afterAll(async () => {
    await apiFetch("PUT", "/settings", { body: originalSettings });
    for (const iam of [LOG_HOST, BACKUP_REC, HISTORY_HOST, DELIVERY_HOST]) {
      const res = await apiFetch("DELETE", `/records/${encodeURIComponent(iam)}`);
      expect([200, 204, 404]).toContain(res.status);
    }
  });

  test("Access Log: TimeRangePicker layout/presets/custom, FilterBar autocomplete, AccessDrawer, Top view, and Pagination", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/#/access");
    await expect(page.locator("#main header h1")).toHaveText("Access Log");
    await expect(page.locator("tbody tr").first()).toBeVisible();

    // Refresh sits to the left of TimeRangePicker
    const refreshBtn = page.getByRole("button", { name: "Refresh" });
    const timePickerBtn = page.getByRole("button", { name: /^Time range:/ });
    const [refreshBox, pickerBox] = await Promise.all([
      refreshBtn.boundingBox(),
      timePickerBtn.boundingBox(),
    ]);
    expect(refreshBox).not.toBeNull();
    expect(pickerBox).not.toBeNull();
    expect(refreshBox.x).toBeLessThan(pickerBox.x);
    expect(refreshBox.x + refreshBox.width).toBeLessThanOrEqual(pickerBox.x + 2);

    // Presets 1h -> 24h -> custom range -> Reset
    await timePickerBtn.click();
    const pickerPopover = page.locator('[popover="auto"]:popover-open');
    await expect(pickerPopover).toBeVisible();
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/access-logs") &&
          res.url().includes("range=1h") &&
          res.status() === 200,
      ),
      pickerPopover.getByRole("button", { name: /Last 1 hour/ }).click(),
    ]);
    await expect(timePickerBtn).toHaveAttribute("aria-label", /Last 1 hour/);

    await timePickerBtn.click();
    await expect(pickerPopover).toBeVisible();
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/access-logs") &&
          res.url().includes("range=24h") &&
          res.status() === 200,
      ),
      pickerPopover.getByRole("button", { name: /Last 24 hours/ }).click(),
    ]);
    await expect(timePickerBtn).toHaveAttribute("aria-label", /Last 24 hours/);

    const nowMs = Date.now();
    await timePickerBtn.click();
    await expect(pickerPopover).toBeVisible();
    await pickerPopover
      .getByLabel("Start")
      .fill(toLocalDatetimeInput(nowMs - 2 * 3_600_000));
    await pickerPopover
      .getByLabel("End")
      .fill(toLocalDatetimeInput(nowMs + 3_600_000));
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/access-logs") &&
          res.url().includes("from=") &&
          res.url().includes("to=") &&
          res.status() === 200,
      ),
      pickerPopover.getByRole("button", { name: "Apply" }).click(),
    ]);
    await expect(timePickerBtn).not.toHaveAttribute("aria-label", /Last 24 hours/);

    await timePickerBtn.click();
    await expect(pickerPopover).toBeVisible();
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/access-logs") &&
          res.url().includes("range=24h") &&
          res.status() === 200,
      ),
      pickerPopover.getByRole("button", { name: "Reset" }).click(),
    ]);
    await expect(timePickerBtn).toHaveAttribute("aria-label", /Last 24 hours/);

    // FilterBar autocomplete -> endpoint:iam -> AccessDrawer
    const filterInput = page.locator("[data-search-input]");
    await filterInput.click();
    await filterInput.fill("endpoint:");
    const suggestions = page.getByRole("listbox", { name: "endpoint suggestions" });
    await expect(suggestions).toBeVisible();
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/access-logs") &&
          res.url().includes("endpoint=iam") &&
          res.status() === 200,
      ),
      suggestions.getByRole("option", { name: /\/iam/ }).click(),
    ]);
    await expect(
      page.getByRole("button", { name: "Remove endpoint:iam filter" }),
    ).toBeVisible();

    const firstRow = page.locator("tbody tr").first();
    await expect(firstRow.locator('th[scope="row"]')).toContainText("/iam");
    await firstRow.click();

    const drawer = page.locator("#main dialog.who-drawer");
    await expect(drawer).toBeVisible();
    await expect(drawer).toContainText("Client & Resolution Metadata");
    await expect(drawer).toContainText("Timestamps");
    await drawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(drawer).toBeHidden();

    // Toggle List | Top -> 5 TopBreakdown cards -> click Top item -> chip added -> List
    const viewModeGroup = page.getByRole("group", { name: "View mode" });
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/access-logs") &&
          res.url().includes("view=top") &&
          res.status() === 200,
      ),
      viewModeGroup.getByRole("button", { name: "Top" }).click(),
    ]);

    const topCards = page.locator("section", {
      has: page.locator("h2", { hasText: /^Top / }),
    });
    await expect(topCards).toHaveCount(5);

    const topIamsCard = page.locator("section", {
      has: page.locator("h2", { hasText: "Top IAMs" }),
    });
    const firstTopIamBtn = topIamsCard.locator("ul button").first();
    await expect(firstTopIamBtn).toBeVisible();
    await firstTopIamBtn.click();
    await expect(
      page.locator('button[aria-label^="Remove iam:"][aria-label$=" filter"]'),
    ).toBeVisible();

    await viewModeGroup.getByRole("button", { name: "List" }).click();
    await page.getByRole("button", { name: "Clear all filters" }).click();
    await expect(page.locator("tbody tr").first()).toBeVisible();

    // Pagination page size change + Next page navigation
    const rowsPerPage = page.getByLabel("Rows per page");
    await expect(rowsPerPage).toBeVisible();
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/access-logs") &&
          res.url().includes("pageSize=25") &&
          res.status() === 200,
      ),
      rowsPerPage.selectOption("25"),
    ]);
    await expect(page.locator("#main")).toContainText("Showing 1–25 of");

    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/access-logs") &&
          res.url().includes("page=2") &&
          res.status() === 200,
      ),
      page.getByRole("button", { name: "Next page" }).click(),
    ]);
    await expect(page.locator("#main")).toContainText("Showing 26–");

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("IP History: transition rendering, source:iam filter, Top drill-down, RecordDrawer, and in-place Refresh spinner", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    try {
      await apiFetch("DELETE", `/records/${encodeURIComponent(HISTORY_HOST)}`);
      const createRes = await apiFetch("POST", "/records", {
        body: { iam: HISTORY_HOST, isAlias: false, ip: "198.51.100.140" },
      });
      expect(createRes.status).toBe(201);

      const iamRes = await rawAppFetch("GET", `/iam/${HISTORY_HOST}/198.51.100.141`);
      expect(iamRes.status).toBe(200);

      await page.goto("/who/#/history");
      await expect(page.locator("#main header h1")).toHaveText("IP History");
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);

      const seededRow = page
        .locator("tbody tr", { hasText: HISTORY_HOST })
        .filter({ hasText: "198.51.100.141" })
        .first();
      await expect(seededRow).toBeVisible();
      await expect(seededRow.locator('td[data-col="Transition"]')).toContainText(
        "198.51.100.140",
      );
      await expect(seededRow.locator('td[data-col="Transition"]')).toContainText(
        "198.51.100.141",
      );
      await expect(seededRow.locator('td[data-col="Source"]')).toContainText("iam");

      // Filter by source:iam via FilterBar autocomplete
      const filterInput = page.locator("[data-search-input]");
      await filterInput.click();
      await filterInput.fill("source:");
      const suggestions = page.getByRole("listbox", { name: "source suggestions" });
      await expect(suggestions).toBeVisible();
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/ip-history") &&
            res.url().includes("source=iam") &&
            res.status() === 200,
        ),
        suggestions.getByRole("option", { name: /^iam\b/ }).click(),
      ]);
      await expect(
        page.getByRole("button", { name: "Remove source:iam filter" }),
      ).toBeVisible();
      await expect(
        page.locator("tbody tr").first().locator('td[data-col="Source"]'),
      ).toContainText("iam");

      // Toggle to Top -> verify 4 cards -> drill down on Top IAMs -> back to List
      const viewModeGroup = page.getByRole("group", { name: "View mode" });
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/ip-history") &&
            res.url().includes("view=top") &&
            res.status() === 200,
        ),
        viewModeGroup.getByRole("button", { name: "Top" }).click(),
      ]);

      const topCards = page.locator("section", {
        has: page.locator("h2", { hasText: /^Top / }),
      });
      await expect(topCards).toHaveCount(4);

      const topIamsCard = page.locator("section", {
        has: page.locator("h2", { hasText: "Top IAMs" }),
      });
      const firstTopIamBtn = topIamsCard.locator("ul button").first();
      await expect(firstTopIamBtn).toBeVisible();
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/ip-history") &&
            res.url().includes("iam=") &&
            res.status() === 200,
        ),
        firstTopIamBtn.click(),
      ]);
      await expect(
        page.locator('button[aria-label^="Remove iam:"][aria-label$=" filter"]'),
      ).toBeVisible();

      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/ip-history") &&
            res.url().includes("view=list") &&
            res.status() === 200,
        ),
        viewModeGroup.getByRole("button", { name: "List" }).click(),
      ]);

      // Click a row -> RecordDrawer opens for that IAM
      const firstRow = page.locator("tbody tr").first();
      await expect(firstRow).toBeVisible();
      const rowIam = (await firstRow.locator('th[scope="row"]').textContent())?.trim();
      expect(rowIam).toBeTruthy();
      await firstRow.click();

      const recordDrawer = page.locator("dialog.who-drawer[open]");
      await expect(recordDrawer).toBeVisible();
      await expect(
        recordDrawer.getByRole("heading", { name: rowIam, level: 1 }),
      ).toBeVisible();
      await recordDrawer.getByRole("button", { name: "Close drawer" }).click();
      await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

      // Intercept /ip-history with a brief in-flight delay and verify single spinning SVG
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
      await page.waitForLoadState("networkidle");

      const refreshBtn = page.getByRole("button", { name: "Refresh" });
      await expect(refreshBtn.locator("svg")).toHaveCount(1);
      await expect(refreshBtn.locator("svg")).not.toHaveClass(/\bspin\b/);

      let releaseRefresh;
      const refreshGate = new Promise((resolve) => {
        releaseRefresh = resolve;
      });
      let markEntered;
      const enteredPromise = new Promise((resolve) => {
        markEntered = resolve;
      });
      const routeHandler = async (route) => {
        markEntered();
        await refreshGate;
        await route.continue();
      };
      await page.route("**/who/api/v1/ip-history*", routeHandler);
      try {
        const resPromise = page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/ip-history") && res.status() === 200,
        );
        await refreshBtn.click();
        await enteredPromise;

        await expect(refreshBtn).toHaveAttribute("aria-busy", "true");
        await expect(refreshBtn.locator("svg")).toHaveCount(1);
        await expect(refreshBtn.locator("svg")).toHaveClass(/\bspin\b/);

        releaseRefresh();
        await resPromise;

        await expect(refreshBtn).not.toHaveAttribute("aria-busy", "true");
        await expect(refreshBtn.locator("svg")).toHaveCount(1);
        await expect(refreshBtn.locator("svg")).not.toHaveClass(/\bspin\b/);
      } finally {
        releaseRefresh?.();
        await page.unroute("**/who/api/v1/ip-history*", routeHandler);
      }

      expect(pageErrors).toEqual([]);
      expect(consoleErrors).toEqual([]);
    } finally {
      await apiFetch("DELETE", `/records/${encodeURIComponent(HISTORY_HOST)}`);
    }
  });

  test("Delivery Log: linked & standalone entries, trigger/status filters, Top drill-down, DeliveryDrawer & RecordDrawer handoff", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);
    let touchId = null;
    let webhookId = null;

    try {
      // Clean any prior fixtures from an interrupted run
      const existingTouch = await apiFetch("GET", "/touch");
      if (existingTouch.ok) {
        for (const t of existingTouch.data?.items ?? []) {
          if (t.iam === DELIVERY_HOST || t.path === DELIVERY_TOUCH_PATH) {
            await apiFetch("DELETE", `/touch/${t.id}`);
          }
        }
      }
      const existingHooks = await apiFetch("GET", "/webhooks");
      if (existingHooks.ok) {
        for (const h of existingHooks.data?.items ?? []) {
          if (h.iam === DELIVERY_HOST) {
            await apiFetch("DELETE", `/webhooks/${h.id}`);
          }
        }
      }
      await apiFetch("DELETE", `/records/${encodeURIComponent(DELIVERY_HOST)}`);

      // Seed record + touch rule, then trigger linked IP change delivery via /iam
      const recRes = await apiFetch("POST", "/records", {
        body: { iam: DELIVERY_HOST, isAlias: false, ip: "198.51.100.150" },
      });
      expect(recRes.status).toBe(201);

      const touchRes = await apiFetch("POST", "/touch", {
        body: { iam: DELIVERY_HOST, path: DELIVERY_TOUCH_PATH },
      });
      expect(touchRes.status).toBe(201);
      touchId = touchRes.data?.id ?? null;
      expect(touchId).toBeTruthy();

      const iamRes = await rawAppFetch("GET", `/iam/${DELIVERY_HOST}/198.51.100.151`);
      expect(iamRes.status).toBe(200);

      await expect
        .poll(
          async () => {
            const res = await apiFetch(
              "GET",
              `/delivery-logs?iam=${encodeURIComponent(DELIVERY_HOST)}&trigger=change&pageSize=1`,
            );
            return res.data?.total ?? 0;
          },
          { timeout: 10_000, intervals: [150] },
        )
        .toBeGreaterThanOrEqual(1);

      // Create webhook against failing sink and trigger standalone manual test
      const hookRes = await apiFetch("POST", "/webhooks", {
        body: {
          iam: DELIVERY_HOST,
          url: DELIVERY_FAIL_HOOK_URL,
          method: "POST",
        },
      });
      expect(hookRes.status).toBe(201);
      webhookId = hookRes.data?.id ?? null;
      expect(webhookId).toBeTruthy();

      const testHookRes = await apiFetch("POST", `/webhooks/${webhookId}/test`);
      expect(testHookRes.status).toBe(200);
      expect(testHookRes.data?.status).toBe("error");
      expect(testHookRes.data?.httpStatus).toBe(500);

      // Open #/deliveries and verify both linked (IP change) and standalone (Manual / Test) rows
      await page.goto("/who/#/deliveries");
      await expect(page.locator("#main header h1")).toHaveText("Delivery Log");
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);

      const linkedRow = page
        .locator("tbody tr", { hasText: DELIVERY_HOST })
        .filter({ hasText: "IP change" })
        .first();
      await expect(linkedRow).toBeVisible();
      await expect(linkedRow.locator('td[data-col="Target"]')).toContainText(
        DELIVERY_TOUCH_PATH,
      );
      await expect(linkedRow.locator('td[data-col="Status"]')).toContainText("OK");

      const manualFailRow = page
        .locator("tbody tr", { hasText: DELIVERY_HOST })
        .filter({ hasText: "Manual / Test" })
        .filter({ hasText: "500 Error" })
        .first();
      await expect(manualFailRow).toBeVisible();
      await expect(manualFailRow.locator('td[data-col="Target"]')).toContainText(
        DELIVERY_FAIL_HOOK_URL,
      );

      // Filter by trigger:manual and status:error via FilterBar autocomplete
      const filterInput = page.locator("[data-search-input]");
      await filterInput.click();
      await filterInput.fill("trigger:");
      const triggerSuggestions = page.getByRole("listbox", {
        name: "trigger suggestions",
      });
      await expect(triggerSuggestions).toBeVisible();
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/delivery-logs") &&
            res.url().includes("trigger=manual") &&
            res.status() === 200,
        ),
        triggerSuggestions.getByRole("option", { name: /^manual\b/ }).click(),
      ]);
      await expect(
        page.getByRole("button", { name: "Remove trigger:manual filter" }),
      ).toBeVisible();

      await filterInput.fill("status:");
      const statusSuggestions = page.getByRole("listbox", {
        name: "status suggestions",
      });
      await expect(statusSuggestions).toBeVisible();
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/delivery-logs") &&
            res.url().includes("status=error") &&
            res.status() === 200,
        ),
        statusSuggestions.getByRole("option", { name: /^error\b/ }).click(),
      ]);
      await expect(
        page.getByRole("button", { name: "Remove status:error filter" }),
      ).toBeVisible();

      // Switch to Top -> drill down on Top IAMs -> back to List
      const viewModeGroup = page.getByRole("group", { name: "View mode" });
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/delivery-logs") &&
            res.url().includes("view=top") &&
            res.status() === 200,
        ),
        viewModeGroup.getByRole("button", { name: "Top" }).click(),
      ]);

      const topCards = page.locator("section", {
        has: page.locator("h2", { hasText: /^Top / }),
      });
      await expect(topCards).toHaveCount(4);

      const topIamsCard = page.locator("section", {
        has: page.locator("h2", { hasText: "Top IAMs" }),
      });
      const delivTopIamBtn = topIamsCard
        .locator("ul button", { hasText: DELIVERY_HOST })
        .first();
      await expect(delivTopIamBtn).toBeVisible();
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/delivery-logs") &&
            res.url().includes(`iam=${DELIVERY_HOST}`) &&
            res.status() === 200,
        ),
        delivTopIamBtn.click(),
      ]);
      await expect(
        page.getByRole("button", { name: `Remove iam:${DELIVERY_HOST} filter` }),
      ).toBeVisible();

      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes("/who/api/v1/delivery-logs") &&
            res.url().includes("view=list") &&
            res.status() === 200,
        ),
        viewModeGroup.getByRole("button", { name: "List" }).click(),
      ]);

      // Click failing delivery row -> DeliveryDrawer opens -> click Record History -> RecordDrawer opens
      const filteredFailRow = page
        .locator("tbody tr", { hasText: DELIVERY_HOST })
        .filter({ hasText: "Manual / Test" })
        .filter({ hasText: "500 Error" })
        .first();
      await expect(filteredFailRow).toBeVisible();
      await filteredFailRow.click();

      const deliveryDrawer = page.locator("#main dialog.who-drawer[open]");
      await expect(deliveryDrawer).toBeVisible();
      await expect(deliveryDrawer).toContainText("simulated webhook failure");
      await expect(deliveryDrawer).toContainText(DELIVERY_FAIL_HOOK_URL);
      await expect(deliveryDrawer).toContainText(
        "Standalone manual test / write (not linked to an IP transition).",
      );

      await deliveryDrawer.getByRole("button", { name: "Record History" }).click();
      await expect(page.locator("#main dialog.who-drawer[open]")).toHaveCount(0);

      const recordDrawer = page.locator("dialog.who-drawer[open]");
      await expect(recordDrawer).toBeVisible();
      await expect(
        recordDrawer.getByRole("heading", { name: DELIVERY_HOST, level: 1 }),
      ).toBeVisible();
      await recordDrawer.getByRole("button", { name: "Close drawer" }).click();
      await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

      expect(pageErrors).toEqual([]);
      expect(consoleErrors).toEqual([]);
    } finally {
      if (webhookId) {
        const res = await apiFetch("DELETE", `/webhooks/${webhookId}`);
        expect([200, 204, 404]).toContain(res.status);
      }
      if (touchId) {
        const res = await apiFetch("DELETE", `/touch/${touchId}`);
        expect([200, 204, 404]).toContain(res.status);
      }
      await apiFetch("DELETE", `/records/${encodeURIComponent(DELIVERY_HOST)}`);
      await fs.promises.rm(path.join(TOUCH_HOST_DIR, DELIVERY_TOUCH_FILE), {
        force: true,
      });
      await resetMockSink();
    }
  });

  test("Audit Log: TimeRangePicker default All time reset, category:record filter, and Top drill-down", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/#/audit");
    await expect(page.locator("#main header h1")).toHaveText("Audit Log");
    await expect(page.locator("tbody tr").first()).toBeVisible();

    const refreshBtn = page.getByRole("button", { name: "Refresh" });
    const timePickerBtn = page.getByRole("button", { name: /^Time range:/ });
    const [refreshBox, pickerBox] = await Promise.all([
      refreshBtn.boundingBox(),
      timePickerBtn.boundingBox(),
    ]);
    expect(refreshBox).not.toBeNull();
    expect(pickerBox).not.toBeNull();
    expect(refreshBox.x).toBeLessThan(pickerBox.x);
    expect(refreshBox.x + refreshBox.width).toBeLessThanOrEqual(pickerBox.x + 2);

    await expect(timePickerBtn).toHaveAttribute("aria-label", /All time/);
    await timePickerBtn.click();
    const pickerPopover = page.locator('[popover="auto"]:popover-open');
    await expect(pickerPopover).toBeVisible();
    await pickerPopover.getByRole("button", { name: /Last 1 hour/ }).click();
    await expect(timePickerBtn).toHaveAttribute("aria-label", /Last 1 hour/);

    await timePickerBtn.click();
    await expect(pickerPopover).toBeVisible();
    await pickerPopover.getByRole("button", { name: "Reset" }).click();
    await expect(timePickerBtn).toHaveAttribute("aria-label", /All time/);

    const filterInput = page.locator("[data-search-input]");
    await filterInput.click();
    await filterInput.fill("category:");
    const suggestions = page.getByRole("listbox", { name: "category suggestions" });
    await expect(suggestions).toBeVisible();
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/audit-logs") &&
          res.url().includes("category=record") &&
          res.status() === 200,
      ),
      suggestions.getByRole("option", { name: /^record\b/ }).click(),
    ]);
    await expect(
      page.getByRole("button", { name: "Remove category:record filter" }),
    ).toBeVisible();
    await expect(
      page.locator("tbody tr").first().locator('td[data-col="Action"]'),
    ).toContainText("record");

    const viewModeGroup = page.getByRole("group", { name: "View mode" });
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/audit-logs") &&
          res.url().includes("view=top") &&
          res.status() === 200,
      ),
      viewModeGroup.getByRole("button", { name: "Top" }).click(),
    ]);

    const topCards = page.locator("section", {
      has: page.locator("h2", { hasText: /^Top / }),
    });
    await expect(topCards).toHaveCount(5);

    const topActionsCard = page.locator("section", {
      has: page.locator("h2", { hasText: "Top Actions" }),
    });
    const firstActionBtn = topActionsCard.locator("ul button").first();
    await expect(firstActionBtn).toBeVisible();
    await firstActionBtn.click();
    await expect(
      page.locator('button[aria-label^="Remove action:"][aria-label$=" filter"]'),
    ).toBeVisible();

    await viewModeGroup.getByRole("button", { name: "List" }).click();
    await expect(page.locator("tbody tr").first()).toBeVisible();

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("Settings: retention persistence, Backup export/merge import, and active session badge", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/#/settings");
    await expect(page.locator("#main header h1")).toHaveText("Settings");

    // 1. Retention persistence across reload
    const retentionSection = page.locator("#settings-retention");
    const accessDaysInput = page.getByLabel(/Access log retention \(days\)/i);
    await expect(accessDaysInput).toHaveValue(
      String(originalSettings.accessLogRetentionDays),
    );

    await accessDaysInput.fill("45");
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().endsWith("/who/api/v1/settings") &&
          res.request().method() === "PUT" &&
          res.status() === 200,
      ),
      retentionSection.getByRole("button", { name: "Save", exact: true }).click(),
    ]);

    await page.reload();
    await expect(page.locator("#main header h1")).toHaveText("Settings");
    await expect(page.getByLabel(/Access log retention \(days\)/i)).toHaveValue("45");

    await page
      .getByLabel(/Access log retention \(days\)/i)
      .fill(String(originalSettings.accessLogRetentionDays));
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().endsWith("/who/api/v1/settings") &&
          res.request().method() === "PUT" &&
          res.status() === 200,
      ),
      page
        .locator("#settings-retention")
        .getByRole("button", { name: "Save", exact: true })
        .click(),
    ]);

    // 2. Export Backup JSON via download event
    const backupSection = page.locator("#settings-backup");
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      backupSection.getByRole("button", { name: "Export JSON" }).click(),
    ]);
    expect(download.suggestedFilename()).toBe("who-backup.json");
    const downloadPath = await download.path();
    expect(downloadPath).toBeTruthy();
    const exported = JSON.parse(await fs.promises.readFile(downloadPath, "utf8"));
    expect(exported).toMatchObject({
      who: expect.any(Array),
      secrets: expect.any(Array),
      ddns: expect.any(Array),
      webhooks: expect.any(Array),
      touch: expect.any(Array),
    });

    // 3. Merge Backup JSON import + /whois verification + cleanup
    const mergeBackup = {
      who: [{ iam: BACKUP_REC, ip: "198.51.100.99" }],
    };
    await page.getByLabel("Backup JSON File").setInputFiles({
      name: "e2e-merge-backup.json",
      mimeType: "application/json",
      buffer: Buffer.from(JSON.stringify(mergeBackup)),
    });
    await expect(backupSection).toContainText("e2e-merge-backup.json");
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.url().includes("/who/api/v1/backup/import") &&
          res.request().method() === "POST" &&
          res.status() === 200,
      ),
      backupSection.getByRole("button", { name: "Import JSON" }).click(),
    ]);

    const importedWhois = await rawAppFetch("GET", `/whois/${BACKUP_REC}`);
    expect(importedWhois.status).toBe(200);
    expect(importedWhois.text.trim()).toBe("198.51.100.99");

    const cleanupBackupRec = await apiFetch("DELETE", `/records/${BACKUP_REC}`);
    expect([200, 204, 404]).toContain(cleanupBackupRec.status);

    // 4. Active Sign-In Sessions shows admin@who.localhost with Current badge
    const sessionsList = page.getByRole("list", { name: "Active OIDC sessions" });
    await expect(sessionsList).toBeVisible();
    const currentSession = sessionsList
      .locator("li", { hasText: ADMIN_USER.email })
      .filter({ hasText: "Current" });
    await expect(currentSession.first()).toBeVisible();

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });
});
