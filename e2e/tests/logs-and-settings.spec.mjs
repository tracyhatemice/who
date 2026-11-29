import fs from "node:fs";
import { expect, test } from "@playwright/test";
import { ADMIN_USER, apiFetch, rawAppFetch } from "./helpers.mjs";

const LOG_HOST = "e2e-log-host";
const BACKUP_REC = "e2e-backup-rec";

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

test.describe("Access Log, Audit Log & Settings", () => {
  test.beforeAll(async () => {
    for (const iam of [LOG_HOST, BACKUP_REC]) {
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
          const iam = await apiFetch(
            "GET",
            `/access-logs?range=1h&endpoint=iam&iam=${LOG_HOST}&pageSize=1`,
          );
          return {
            total: all.data?.total ?? 0,
            iamTotal: iam.data?.total ?? 0,
          };
        },
        { timeout: 10_000, intervals: [150] },
      )
      .toEqual({
        total: expect.any(Number),
        iamTotal: expect.any(Number),
      });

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
    for (const iam of [LOG_HOST, BACKUP_REC]) {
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
