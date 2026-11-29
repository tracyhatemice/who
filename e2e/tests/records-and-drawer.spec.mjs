import { expect, test } from "@playwright/test";
import { apiFetch, rawAppFetch } from "./helpers.mjs";

const MAIN_RECORD = "e2e-rec-main";
const EPHEMERAL_RECORD = "e2e-rec-eph";
const ALIAS_RECORD = "e2e-alias-group";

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

function recordRow(page, iam) {
  return page.locator(`tr[aria-label="Inspect history for ${iam}"]`);
}

test.describe("Records CRUD, Ephemeral Persist, Alias Drawer & Bearer Token Lifecycle", () => {
  test.beforeAll(async () => {
    for (const iam of [ALIAS_RECORD, MAIN_RECORD, EPHEMERAL_RECORD]) {
      await apiFetch("DELETE", `/records/${encodeURIComponent(iam)}`);
    }
  });

  test.afterAll(async () => {
    for (const iam of [ALIAS_RECORD, MAIN_RECORD, EPHEMERAL_RECORD]) {
      const res = await apiFetch("DELETE", `/records/${encodeURIComponent(iam)}`);
      expect([200, 204, 404]).toContain(res.status);
    }
  });

  test("exercises plain CRUD, ephemeral persist, alias drawer navigation, token auth, filter chips, and delete", async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    await page.goto("/who/#/records");
    await expect(page.locator("#main header h1")).toHaveText("Records");

    // 1. Plain record add + /whois verification
    await page.getByRole("button", { name: "New Record" }).click();
    let dialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: "Create Record or Alias", level: 1 }),
    });
    await expect(dialog).toBeVisible();
    await dialog.locator("#record-iam-input").fill(MAIN_RECORD);
    await dialog.locator("#record-ip-input").fill("198.51.100.51");
    await dialog.getByRole("button", { name: "Create Record" }).click();
    await expect(dialog).toBeHidden();

    const mainRow = recordRow(page, MAIN_RECORD);
    await expect(mainRow).toBeVisible();
    await expect(mainRow.locator('td[data-col="State & Type"]')).toContainText("Persisted");
    await expect(mainRow.locator('td[data-col="State & Type"]')).toContainText("IPv4");
    await expect(mainRow.locator('td[data-col="Current IP(s)"]')).toContainText("198.51.100.51");

    const whoisCreated = await rawAppFetch("GET", `/whois/${MAIN_RECORD}`);
    expect(whoisCreated.status).toBe(200);
    expect(whoisCreated.text.trim()).toBe("198.51.100.51");

    // 2. Plain record edit + /whois verification
    await mainRow.getByRole("button", { name: `Edit ${MAIN_RECORD}` }).click();
    dialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: `Edit ${MAIN_RECORD}`, level: 1 }),
    });
    await expect(dialog).toBeVisible();
    await dialog.locator("#record-ip-input").fill("198.51.100.52");
    await dialog.getByRole("button", { name: "Save Changes" }).click();
    await expect(dialog).toBeHidden();

    await expect(mainRow.locator('td[data-col="Current IP(s)"]')).toContainText("198.51.100.52");
    const whoisEdited = await rawAppFetch("GET", `/whois/${MAIN_RECORD}`);
    expect(whoisEdited.status).toBe(200);
    expect(whoisEdited.text.trim()).toBe("198.51.100.52");

    // 3. Ephemeral record -> Persist flow
    const ephRes = await rawAppFetch("GET", `/iam/${EPHEMERAL_RECORD}/198.51.100.61`);
    expect(ephRes.status).toBe(200);
    expect(ephRes.text.trim()).toBe("198.51.100.61");

    await page.getByRole("button", { name: "Refresh" }).click();
    const ephRow = recordRow(page, EPHEMERAL_RECORD);
    await expect(ephRow).toBeVisible();
    await expect(ephRow.locator('td[data-col="State & Type"]')).toContainText("Ephemeral");

    const ephMenuTrigger = ephRow.getByRole("button", {
      name: `More actions for ${EPHEMERAL_RECORD}`,
    });
    await ephMenuTrigger.click();
    const openMenu = page.locator('[popover="auto"]:popover-open');
    await expect(openMenu).toBeVisible();
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    // Toggling the trigger closed must not bubble to row click / RecordDrawer.
    await ephMenuTrigger.click();
    await expect(openMenu).toHaveCount(0);
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);

    await ephMenuTrigger.click();
    await expect(openMenu).toBeVisible();
    await openMenu.locator("button", { hasText: "Persist to SQLite" }).click();
    await expect(openMenu).toHaveCount(0);
    await expect(page.locator("dialog.who-drawer[open]")).toHaveCount(0);
    await expect(ephRow.locator('td[data-col="State & Type"]')).toContainText("Persisted");

    // 4. Alias create + IAM Name column verification + /whois verification
    await page.getByRole("button", { name: "New Record" }).click();
    dialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: "Create Record or Alias", level: 1 }),
    });
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: "Alias Group" }).click();
    await dialog.locator("#record-iam-input").fill(ALIAS_RECORD);

    const memberInput = dialog.locator("#alias-member-input");
    await memberInput.fill(MAIN_RECORD);
    await memberInput.press("Enter");
    await memberInput.fill(EPHEMERAL_RECORD);
    await memberInput.press("Enter");
    await dialog.getByRole("button", { name: "Create Alias" }).click();
    await expect(dialog).toBeHidden();

    const aliasRow = recordRow(page, ALIAS_RECORD);
    await expect(aliasRow).toBeVisible();
    await expect(aliasRow.locator('td[data-col="State & Type"]')).toContainText("Persisted");
    await expect(aliasRow.locator('td[data-col="State & Type"]')).toContainText("Alias");

    // IAM Name cell must show only the alias name (no "->" or member names).
    const aliasNameCell = aliasRow.locator('th[scope="row"]');
    await expect(aliasNameCell).toHaveText(ALIAS_RECORD);
    await expect(aliasNameCell).not.toContainText("→");
    await expect(aliasNameCell).not.toContainText(MAIN_RECORD);
    await expect(aliasNameCell).not.toContainText(EPHEMERAL_RECORD);

    const whoisAlias = await rawAppFetch("GET", `/whois/${ALIAS_RECORD}`);
    expect(whoisAlias.status).toBe(200);
    expect(whoisAlias.text.trim()).toBe("198.51.100.52\n198.51.100.61");

    // 4b. Alias edit (remove member -> verify /whois -> restore member)
    await aliasRow.getByRole("button", { name: `Edit ${ALIAS_RECORD}` }).click();
    dialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: `Edit ${ALIAS_RECORD}`, level: 1 }),
    });
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: `Remove ${EPHEMERAL_RECORD}` }).click();
    await dialog.getByRole("button", { name: "Save Changes" }).click();
    await expect(dialog).toBeHidden();

    const whoisAliasEdited = await rawAppFetch("GET", `/whois/${ALIAS_RECORD}`);
    expect(whoisAliasEdited.status).toBe(200);
    expect(whoisAliasEdited.text.trim()).toBe("198.51.100.52");

    await aliasRow.getByRole("button", { name: `Edit ${ALIAS_RECORD}` }).click();
    await expect(dialog).toBeVisible();
    await dialog.locator("#alias-member-input").fill(EPHEMERAL_RECORD);
    await dialog.locator("#alias-member-input").press("Enter");
    await dialog.getByRole("button", { name: "Save Changes" }).click();
    await expect(dialog).toBeHidden();

    const whoisAliasRestored = await rawAppFetch("GET", `/whois/${ALIAS_RECORD}`);
    expect(whoisAliasRestored.status).toBe(200);
    expect(whoisAliasRestored.text.trim()).toBe("198.51.100.52\n198.51.100.61");

    // 5. Alias RecordDrawer inspection + member IP update history + member chip jump
    await aliasRow.click();
    const drawer = page.locator("dialog.who-drawer[open]");
    await expect(drawer).toBeVisible();
    await expect(
      drawer.getByRole("heading", { name: ALIAS_RECORD, level: 1 }),
    ).toBeVisible();
    await expect(
      drawer.getByRole("button", { name: MAIN_RECORD, exact: true }),
    ).toBeVisible();
    await expect(
      drawer.getByRole("button", { name: EPHEMERAL_RECORD, exact: true }),
    ).toBeVisible();

    const updateMainRes = await rawAppFetch("GET", `/iam/${MAIN_RECORD}/198.51.100.53`);
    expect(updateMainRes.status).toBe(200);
    expect(updateMainRes.text.trim()).toBe("198.51.100.53");

    await drawer.getByRole("button", { name: "Refresh" }).click();
    const latestHistoryItem = drawer.locator("ol > li").first();
    const memberBadgeBtn = latestHistoryItem.getByRole("button", {
      name: `Inspect member record ${MAIN_RECORD}`,
    });
    await expect(memberBadgeBtn).toBeVisible();
    await expect(latestHistoryItem).toContainText("198.51.100.52");
    await expect(latestHistoryItem).toContainText("198.51.100.53");

    const oldIpEl = latestHistoryItem.getByText("198.51.100.52", { exact: true });
    const newIpEl = latestHistoryItem.getByText("198.51.100.53", { exact: true });
    const timeEl = latestHistoryItem.locator("div.text-right");
    const [badgeBox, oldBox, newBox, timeBox] = await Promise.all([
      memberBadgeBtn.boundingBox(),
      oldIpEl.boundingBox(),
      newIpEl.boundingBox(),
      timeEl.boundingBox(),
    ]);
    expect(badgeBox).not.toBeNull();
    expect(oldBox).not.toBeNull();
    expect(newBox).not.toBeNull();
    expect(timeBox).not.toBeNull();
    expect(badgeBox.x + badgeBox.width).toBeLessThanOrEqual(timeBox.x);
    expect(oldBox.x + oldBox.width).toBeLessThan(newBox.x);
    expect(Math.abs(oldBox.y - newBox.y)).toBeLessThan(8);

    // Click member chip to jump directly to e2e-rec-main's drawer.
    await drawer.getByRole("button", { name: MAIN_RECORD, exact: true }).click();
    await expect(
      drawer.getByRole("heading", { name: MAIN_RECORD, level: 1 }),
    ).toBeVisible();
    await expect(drawer).toContainText("198.51.100.53");

    await drawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(drawer).toHaveCount(0);
    await expect(page.locator("dialog.who-drawer")).toBeHidden();

    await page.locator("#main").getByRole("button", { name: "Refresh" }).click();
    await expect(mainRow.locator('td[data-col="Current IP(s)"]')).toContainText("198.51.100.53");

    // 6. Bearer token lifecycle via ActionMenu -> Reveal Dialog -> /iam check -> Clear Token
    await mainRow
      .getByRole("button", { name: `More actions for ${MAIN_RECORD}` })
      .click();
    await expect(openMenu).toBeVisible();
    await openMenu.locator("button", { hasText: "Add Token" }).click();

    const tokenDialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: "Bearer Token Generated", level: 1 }),
    });
    await expect(tokenDialog).toBeVisible();
    const plaintextToken = (
      await tokenDialog
        .locator('div:has(> button[aria-label="Copy bearer token"]) code')
        .textContent()
    ).trim();
    expect(plaintextToken.length).toBeGreaterThan(16);
    await tokenDialog.getByRole("button", { name: "I've saved this token" }).click();
    await expect(tokenDialog).toBeHidden();

    await expect(mainRow.locator('td[data-col="/iam Auth"]')).toContainText("Token");

    const unauthUpdate = await rawAppFetch("GET", `/iam/${MAIN_RECORD}/198.51.100.54`);
    expect(unauthUpdate.status).toBe(401);

    const authUpdate = await rawAppFetch("GET", `/iam/${MAIN_RECORD}/198.51.100.54`, {
      headers: { Authorization: `Bearer ${plaintextToken}` },
    });
    expect(authUpdate.status).toBe(200);
    expect(authUpdate.text.trim()).toBe("198.51.100.54");

    await mainRow
      .getByRole("button", { name: `More actions for ${MAIN_RECORD}` })
      .click();
    await expect(openMenu).toBeVisible();
    await openMenu.locator("button", { hasText: "Clear Token" }).click();

    const clearConfirm = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", {
        name: `Clear bearer token for ${MAIN_RECORD}?`,
        level: 1,
      }),
    });
    await expect(clearConfirm).toBeVisible();
    await clearConfirm.getByRole("button", { name: "Clear Token", exact: true }).click();
    await expect(clearConfirm).toBeHidden();
    await expect(mainRow.locator('td[data-col="/iam Auth"]')).toContainText("Open");

    // 7. FilterBar structured chips + Pagination + Delete verification
    const filterInput = page.locator("[data-search-input]");
    await filterInput.click();
    await filterInput.fill("state:persisted ");
    await expect(
      page.getByRole("button", { name: "Remove state:persisted filter" }),
    ).toBeVisible();
    await filterInput.fill("type:alias ");
    await expect(
      page.getByRole("button", { name: "Remove type:alias filter" }),
    ).toBeVisible();

    await expect(aliasRow).toBeVisible();
    await expect(mainRow).toHaveCount(0);
    await expect(ephRow).toHaveCount(0);

    await page.getByRole("button", { name: "Clear all filters" }).click();
    await page.keyboard.press("Escape");
    await expect(page.locator("[data-search-input]")).toHaveAttribute("aria-expanded", "false");
    await expect(mainRow).toBeVisible();
    await expect(ephRow).toBeVisible();
    await expect(aliasRow).toBeVisible();
    await expect(page.getByLabel("Rows per page")).toBeVisible();
    await expect(page.getByRole("navigation", { name: "Pagination" })).toBeVisible();

    for (const iam of [ALIAS_RECORD, MAIN_RECORD, EPHEMERAL_RECORD]) {
      const row = recordRow(page, iam);
      await row.getByRole("button", { name: `Delete ${iam}` }).click();
      const deleteConfirm = page.locator("dialog[open]").filter({
        has: page.getByRole("heading", { name: `Delete ${iam}?`, level: 1 }),
      });
      await expect(deleteConfirm).toBeVisible();
      await deleteConfirm.getByRole("button", { name: "Delete", exact: true }).click();
      await expect(deleteConfirm).toBeHidden();
      await expect(row).toHaveCount(0);
    }

    const whoisDeleted = await rawAppFetch("GET", `/whois/${MAIN_RECORD}`);
    expect(whoisDeleted.status).toBe(404);

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });
});
