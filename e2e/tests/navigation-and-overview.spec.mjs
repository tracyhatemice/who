import { expect, test } from "@playwright/test";
import { APP_URL } from "./helpers.mjs";

const SECTIONS = [
  { id: "overview", label: "Overview" },
  { id: "records", label: "Records" },
  { id: "ddns", label: "DDNS" },
  { id: "webhooks", label: "Webhooks" },
  { id: "touch", label: "Touch Files" },
  { id: "access", label: "Access Log" },
  { id: "history", label: "IP History" },
  { id: "deliveries", label: "Delivery Log" },
  { id: "audit", label: "Audit Log" },
  { id: "settings", label: "Settings" },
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

test.describe("Desktop Navigation, Overview, Shortcuts, Theme & Zero Idle Polling", () => {
  test("loads Overview KPI cards and 24h traffic chart with zero console or page errors", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/");
    await expect(page).toHaveURL(`${APP_URL}/who/#/overview`);
    await expect(
      page.locator("#main header h1"),
    ).toHaveText("Overview");

    const kpiSection = page.locator('section[aria-label="Key metrics"]');
    await expect(kpiSection).toBeVisible();
    await expect(kpiSection.getByText("Managed Records")).toBeVisible();
    await expect(kpiSection.getByText("24h IP Changes")).toBeVisible();
    await expect(kpiSection.getByText("DDNS Health")).toBeVisible();
    await expect(kpiSection.getByText("24h Traffic")).toBeVisible();

    const chartSection = page.locator('section[aria-label="24-hour request volume"]');
    await expect(chartSection).toBeVisible();
    await expect(
      chartSection.getByRole("heading", { name: "24-Hour Request Strip", level: 2 }),
    ).toBeVisible();
    await expect(
      chartSection.getByRole("group", { name: "Hourly request buckets" }),
    ).toBeVisible();

    await expect(
      page.getByRole("heading", { name: "Recent IP Transitions", level: 2 }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Recent Delivery Failures", level: 2 }),
    ).toBeVisible();

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("navigates across all 10 sections via Sidebar and redirects legacy integrations routes", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/");
    await expect(page.locator("#main header h1")).toHaveText("Overview");

    const sidebar = page.locator('aside[aria-label="Main navigation"]');
    for (const section of SECTIONS) {
      await sidebar.getByRole("link", { name: section.label, exact: true }).click();
      await expect(page).toHaveURL(`${APP_URL}/who/#/${section.id}`);
      await expect(page.locator("#main header h1")).toHaveText(section.label);
    }

    // Legacy hashchange redirect: #/integrations -> #/ddns
    await page.goto("/who/#/integrations");
    await expect(page).toHaveURL(`${APP_URL}/who/#/ddns`);
    await expect(page.locator("#main header h1")).toHaveText("DDNS");

    // Cold load legacy redirect: #/integrations/webhooks -> #/webhooks
    await page.goto("about:blank");
    await page.goto("/who/#/integrations/webhooks");
    await expect(page).toHaveURL(`${APP_URL}/who/#/webhooks`);
    await expect(page.locator("#main header h1")).toHaveText("Webhooks");

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("supports keyboard navigation chords (g r, g h, g l, g a), slash search focus, and Ctrl+B sidebar toggle", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/#/overview");
    const mainHeading = page.locator("#main header h1");
    await expect(mainHeading).toHaveText("Overview");

    // Ensure focus is outside any form field before sending chord shortcuts.
    await mainHeading.click();

    await page.keyboard.press("g");
    await page.keyboard.press("r");
    await expect(page).toHaveURL(`${APP_URL}/who/#/records`);
    await expect(mainHeading).toHaveText("Records");

    await page.keyboard.press("g");
    await page.keyboard.press("h");
    await expect(page).toHaveURL(`${APP_URL}/who/#/history`);
    await expect(mainHeading).toHaveText("IP History");

    await page.keyboard.press("g");
    await page.keyboard.press("l");
    await expect(page).toHaveURL(`${APP_URL}/who/#/deliveries`);
    await expect(mainHeading).toHaveText("Delivery Log");

    await page.keyboard.press("g");
    await page.keyboard.press("a");
    await expect(page).toHaveURL(`${APP_URL}/who/#/audit`);
    await expect(mainHeading).toHaveText("Audit Log");

    await page.keyboard.press("/");
    await expect(page.locator("[data-search-input]")).toBeFocused();

    const sidebar = page.locator('aside[aria-label="Main navigation"]');
    const sidebarWrapper = sidebar.locator("..");
    await expect(sidebarWrapper).not.toHaveAttribute("inert", "");
    await expect(
      sidebar.getByRole("button", { name: "Collapse sidebar" }),
    ).toBeVisible();

    await page.keyboard.press("Control+b");
    await expect(sidebarWrapper).toHaveAttribute("inert", "");
    await expect(
      page.getByRole("button", { name: "Expand sidebar" }),
    ).toBeVisible();

    await page.keyboard.press("Control+b");
    await expect(sidebarWrapper).not.toHaveAttribute("inert", "");
    await expect(
      page.getByRole("button", { name: "Expand sidebar" }),
    ).toHaveCount(0);

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("persists light/dark theme toggle across page reload", async ({ page }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/#/overview");
    await expect(page.locator("#main header h1")).toHaveText("Overview");

    const html = page.locator("html");
    const sidebar = page.locator('aside[aria-label="Main navigation"]');
    const initiallyDark = await html.evaluate((el) => el.classList.contains("dark"));

    const toggleName = initiallyDark ? "Switch to light theme" : "Switch to dark theme";
    await sidebar.getByRole("button", { name: toggleName }).click();
    await expect
      .poll(() => html.evaluate((el) => el.classList.contains("dark")))
      .toBe(!initiallyDark);

    await page.reload();
    await expect(page.locator("#main header h1")).toHaveText("Overview");
    await expect
      .poll(() => html.evaluate((el) => el.classList.contains("dark")))
      .toBe(!initiallyDark);

    // Restore original theme state so subsequent tests start cleanly.
    const restoreName = !initiallyDark ? "Switch to light theme" : "Switch to dark theme";
    await sidebar.getByRole("button", { name: restoreName }).click();
    await expect
      .poll(() => html.evaluate((el) => el.classList.contains("dark")))
      .toBe(initiallyDark);

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("deep-links from Overview KPI and section links to IP History and Delivery Log", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/#/overview");
    const mainHeading = page.locator("#main header h1");
    const sidebar = page.locator('aside[aria-label="Main navigation"]');
    const kpiSection = page.locator('section[aria-label="Key metrics"]');

    await expect(mainHeading).toHaveText("Overview");
    await expect(kpiSection).toBeVisible();

    // 1. 24h IP Changes KPI card -> #/history?range=24h
    await kpiSection.getByRole("button", { name: /24h IP Changes/i }).click();
    await expect(page).toHaveURL(`${APP_URL}/who/#/history?range=24h`);
    await expect(mainHeading).toHaveText("IP History");
    const timePickerBtn = page.getByRole("button", { name: /^Time range:/ });
    await expect(timePickerBtn).toHaveAttribute("aria-label", /Last 24 hours/);
    await expect(timePickerBtn).toContainText("Last 24 hours");

    // 2. Clicking bare sidebar IP History resets range back to All time
    await sidebar.getByRole("link", { name: "IP History", exact: true }).click();
    await expect(page).toHaveURL(`${APP_URL}/who/#/history`);
    await expect(timePickerBtn).toHaveAttribute("aria-label", /All time/);
    await expect(timePickerBtn).toContainText("All time");

    // 3. Overview -> Recent IP Transitions "All history" -> #/history
    await sidebar.getByRole("link", { name: "Overview", exact: true }).click();
    await expect(mainHeading).toHaveText("Overview");
    await expect(kpiSection).toBeVisible();
    const recentTransitionsSection = page.locator("section", {
      has: page.getByRole("heading", { name: "Recent IP Transitions", level: 2 }),
    });
    await recentTransitionsSection
      .getByRole("button", { name: /All history/i })
      .click();
    await expect(page).toHaveURL(`${APP_URL}/who/#/history`);
    await expect(mainHeading).toHaveText("IP History");

    // 4. Overview -> Recent Delivery Failures "All failures" -> #/deliveries?status=error
    await sidebar.getByRole("link", { name: "Overview", exact: true }).click();
    await expect(mainHeading).toHaveText("Overview");
    await expect(kpiSection).toBeVisible();
    const recentFailuresSection = page.locator("section", {
      has: page.getByRole("heading", { name: "Recent Delivery Failures", level: 2 }),
    });
    await recentFailuresSection
      .getByRole("button", { name: /All failures/i })
      .click();
    await expect(page).toHaveURL(`${APP_URL}/who/#/deliveries?status=error`);
    await expect(mainHeading).toHaveText("Delivery Log");
    await expect(
      page.getByRole("button", { name: "Remove status:error filter" }),
    ).toBeVisible();

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test("triggers zero idle polling /api/v1/ requests on Overview, Records, DDNS, IP History, Delivery Log, and Settings", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    const targets = [
      {
        id: "overview",
        heading: "Overview",
        readyLocator: () => page.locator('section[aria-label="Key metrics"]'),
      },
      {
        id: "records",
        heading: "Records",
        readyLocator: () => page.locator("#main header h1"),
      },
      {
        id: "ddns",
        heading: "DDNS",
        readyLocator: () => page.locator("#main header h1"),
      },
      {
        id: "history",
        heading: "IP History",
        readyLocator: () => page.locator("#main header h1"),
      },
      {
        id: "deliveries",
        heading: "Delivery Log",
        readyLocator: () => page.locator("#main header h1"),
      },
      {
        id: "settings",
        heading: "Settings",
        readyLocator: () => page.locator("#settings-backup"),
      },
    ];

    for (const target of targets) {
      await page.goto(`/who/#/${target.id}`);
      await expect(page.locator("#main header h1")).toHaveText(target.heading);
      await expect(target.readyLocator()).toBeVisible();
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
      await page.waitForLoadState("networkidle");

      const idleRequests = [];
      const onRequest = (req) => {
        if (req.url().includes("/who/api/v1/")) {
          idleRequests.push(`${req.method()} ${req.url()}`);
        }
      };

      page.on("request", onRequest);
      await page.waitForTimeout(3000);
      page.off("request", onRequest);

      expect(idleRequests, `Unexpected idle API calls on #/${target.id}`).toEqual([]);
    }

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });
});
