import fs from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import {
  TOUCH_HOST_DIR,
  apiFetch,
  getSinkRequests,
  rawAppFetch,
  readTouchFile,
  resetMockSink,
  waitForSinkRequest,
} from "./helpers.mjs";

const HOST_IAM = "e2e-fx-host";
const ALIAS_IAM = "e2e-fx-alias";
const SECRET_NAME = "e2e-r53-sec";
const ACCESS_KEY = "AKIAIOSFODNN7EXAMPLE";
const SECRET_KEY = "e2e-secret-access-key-0123456789";
const DDNS_DOMAIN = "ddns.e2e.example";
const HOOK_OK_URL = "http://mock-sink:9999/hook/e2e";
const HOOK_FAIL_URL = "http://mock-sink:9999/hook/fail";
const TOUCH_PATH_1 = "/touch/e2e-alias.json";
const TOUCH_FILE_1 = "e2e-alias.json";
const TOUCH_PATH_2 = "/touch/e2e-alias-v2.json";
const TOUCH_FILE_2 = "e2e-alias-v2.json";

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

async function cleanupSideEffectFixtures() {
  const touchRes = await apiFetch("GET", "/touch");
  if (touchRes.ok) {
    for (const item of touchRes.data?.items ?? []) {
      if (
        item.iam === ALIAS_IAM ||
        item.iam === HOST_IAM ||
        item.path === TOUCH_PATH_1 ||
        item.path === TOUCH_PATH_2
      ) {
        const del = await apiFetch("DELETE", `/touch/${item.id}`);
        expect([200, 204, 404]).toContain(del.status);
      }
    }
  }

  const whRes = await apiFetch("GET", "/webhooks");
  if (whRes.ok) {
    for (const item of whRes.data?.items ?? []) {
      if (
        item.iam === HOST_IAM ||
        item.url === HOOK_OK_URL ||
        item.url === HOOK_FAIL_URL
      ) {
        const del = await apiFetch("DELETE", `/webhooks/${item.id}`);
        expect([200, 204, 404]).toContain(del.status);
      }
    }
  }

  const ddnsRes = await apiFetch("GET", "/ddns");
  if (ddnsRes.ok) {
    for (const item of ddnsRes.data?.items ?? []) {
      if (item.iam === HOST_IAM || item.domain === DDNS_DOMAIN) {
        const del = await apiFetch("DELETE", `/ddns/${item.id}`);
        expect([200, 204, 404]).toContain(del.status);
      }
    }
  }

  const secRes = await apiFetch("GET", "/secrets");
  if (secRes.ok) {
    for (const sec of secRes.data?.items ?? []) {
      if (sec.name === SECRET_NAME) {
        const del = await apiFetch("DELETE", `/secrets/${sec.id}`);
        expect([200, 204, 404]).toContain(del.status);
      }
    }
  }

  for (const iam of [ALIAS_IAM, HOST_IAM]) {
    const del = await apiFetch("DELETE", `/records/${encodeURIComponent(iam)}`);
    expect([200, 204, 404]).toContain(del.status);
  }

  for (const filename of [TOUCH_FILE_1, TOUCH_FILE_2]) {
    await fs.promises.rm(path.join(TOUCH_HOST_DIR, filename), { force: true });
  }
}

test.describe("DDNS, Webhooks, Touch Files CRUD & Live Side Effects", () => {
  test.beforeAll(async () => {
    await cleanupSideEffectFixtures();
    await resetMockSink();

    const hostCreate = await apiFetch("POST", "/records", {
      body: { iam: HOST_IAM, isAlias: false, ip: "198.51.100.70" },
    });
    expect(hostCreate.status).toBe(201);

    const aliasCreate = await apiFetch("POST", "/records", {
      body: { iam: ALIAS_IAM, isAlias: true, alias: [HOST_IAM] },
    });
    expect(aliasCreate.status).toBe(201);
  });

  test.afterAll(async () => {
    await cleanupSideEffectFixtures();
    await resetMockSink();
  });

  test("verifies Provider Secrets, DDNS Route53 XML, Webhooks, and Touch disk JSON end-to-end", async ({
    page,
  }) => {
    test.setTimeout(60_000);
    const { pageErrors, consoleErrors } = attachErrorCollector(page);

    // =========================================================================
    // 1. Provider Secrets + DDNS CRUD & Live Route53 Side Effects
    // =========================================================================
    await page.goto("/who/#/ddns");
    await expect(page.locator("#main header h1")).toHaveText("DDNS");

    await page.getByRole("button", { name: "New DDNS Rule" }).click();
    const ddnsDialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: /DDNS Rule/i, level: 1 }),
    });
    await expect(ddnsDialog).toBeVisible();

    await ddnsDialog.getByRole("button", { name: "New Secret" }).click();
    const secretDialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: "New Provider Secret", level: 1 }),
    });
    await expect(secretDialog).toBeVisible();

    await secretDialog.getByLabel(/Secret Name/i).fill(SECRET_NAME);
    await secretDialog.getByLabel(/AWS Access Key ID/i).fill(ACCESS_KEY);
    await secretDialog.getByLabel(/AWS Secret Access Key/i).fill(SECRET_KEY);
    await secretDialog.getByRole("button", { name: "Create Secret" }).click();
    await expect(secretDialog).toBeHidden();

    await expect(ddnsDialog.locator('select[name="secretId"]')).toContainText(SECRET_NAME);
    await ddnsDialog.getByLabel(/IAM Host Record/i).fill(HOST_IAM);
    await ddnsDialog.getByLabel(/DNS Domain/i).fill(DDNS_DOMAIN);
    await ddnsDialog.getByLabel(/Hosted Zone ID/i).fill("Z1E2EZONE");
    await ddnsDialog.getByLabel(/TTL \(seconds\)/i).fill("120");
    await expect(ddnsDialog.getByLabel("Auto (A/AAAA)")).toBeChecked();
    await ddnsDialog.getByRole("button", { name: "Create Rule" }).click();
    await expect(ddnsDialog).toBeHidden();

    const ddnsRow = page.locator("tbody tr", { hasText: DDNS_DOMAIN });
    await expect(ddnsRow).toBeVisible();
    const ddnsDomainCell = ddnsRow.locator('th[scope="row"]');
    await expect(ddnsDomainCell).toContainText(DDNS_DOMAIN);
    await expect(ddnsDomainCell).not.toContainText("Zone:");
    await expect(ddnsDomainCell).not.toContainText("Z1E2EZONE");

    const ddnsProviderCell = ddnsRow.locator('td[data-col="Provider"]');
    await expect(ddnsProviderCell).toContainText("AWS Route53");
    await expect(ddnsProviderCell).not.toContainText(SECRET_NAME);

    // Verify ON DELETE RESTRICT guard in Settings -> Provider Secrets
    await page.goto("/who/#/settings/secrets");
    await expect(page.locator("#main header h1")).toHaveText("Settings");
    const secretRow = page.locator("#settings-secrets tbody tr", {
      has: page.locator('th[scope="row"]', { hasText: SECRET_NAME }),
    });
    await expect(secretRow).toBeVisible();
    await expect(secretRow).toContainText(ACCESS_KEY);
    await expect(secretRow).not.toContainText(SECRET_KEY);
    await expect(secretRow).toContainText("1 rule");
    const secretDeleteBtn = secretRow.getByRole("button", {
      name: `Delete secret ${SECRET_NAME}`,
    });
    await expect(secretDeleteBtn).toBeDisabled();

    // Check UI masking inside Edit SecretModal plus API masking
    await secretRow.getByRole("button", { name: `Edit secret ${SECRET_NAME}` }).click();
    const editSecretDialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: "Edit Provider Secret", level: 1 }),
    });
    await expect(editSecretDialog).toBeVisible();
    await expect(editSecretDialog.locator('input[name="access_key"]')).toHaveValue(
      ACCESS_KEY,
    );
    const editSecretKeyInput = editSecretDialog.locator('input[name="secret_key"]');
    await expect(editSecretKeyInput).toHaveAttribute("placeholder", /^••••••••/);
    await expect(editSecretKeyInput).toHaveValue("");
    await expect(editSecretDialog).not.toContainText(SECRET_KEY);
    await editSecretDialog.getByRole("button", { name: "Cancel" }).click();
    await expect(editSecretDialog).toBeHidden();

    const secretsApiRes = await apiFetch("GET", "/secrets");
    expect(secretsApiRes.status).toBe(200);
    const createdSecret = (secretsApiRes.data?.items ?? []).find(
      (s) => s.name === SECRET_NAME,
    );
    expect(createdSecret).toBeTruthy();
    expect(createdSecret.credentials?.secret_key).toBe("••••••••");
    const blockedDeleteRes = await apiFetch("DELETE", `/secrets/${createdSecret.id}`);
    expect(blockedDeleteRes.status).toBe(409);

    // Trigger live DDNS Route53 XML UPSERT via /iam
    await resetMockSink();
    const ddnsIamRes = await rawAppFetch("GET", `/iam/${HOST_IAM}/198.51.100.71`);
    expect(ddnsIamRes.status).toBe(200);

    const ddnsReq = await waitForSinkRequest(
      (entry) =>
        entry.path === "/2013-04-01/hostedzone/Z1E2EZONE/rrset" &&
        entry.body.includes("<Value>198.51.100.71</Value>"),
      { kind: "ddns", timeoutMs: 10_000 },
    );
    expect(ddnsReq.headers.authorization).toMatch(
      new RegExp(
        `^AWS4-HMAC-SHA256 Credential=${ACCESS_KEY}/\\d{8}/us-east-1/route53/aws4_request, SignedHeaders=content-type;host;x-amz-date, Signature=[0-9a-f]{64}$`,
      ),
    );
    expect(ddnsReq.body).toContain(`<Name>${DDNS_DOMAIN}.</Name>`);
    expect(ddnsReq.body).toContain("<Action>UPSERT</Action>");
    expect(ddnsReq.body).toContain("<Type>A</Type>");
    expect(ddnsReq.body).toContain("<TTL>120</TTL>");
    expect(ddnsReq.body).toContain("<Value>198.51.100.71</Value>");

    // Return to DDNS page and confirm 200 OK badge + RecordDrawer delivery entry
    await page.goto("/who/#/ddns");
    await expect(page.locator("#main header h1")).toHaveText("DDNS");
    await expect
      .poll(
        async () => {
          await page.getByRole("button", { name: "Refresh" }).click();
          return await ddnsRow.locator('td[data-col="Last Delivery"]').textContent();
        },
        { timeout: 10_000, intervals: [300] },
      )
      .toContain("200 OK");

    await ddnsRow.getByRole("button", { name: HOST_IAM, exact: true }).click();
    const drawer = page.locator("dialog.who-drawer[open]");
    await expect(drawer).toBeVisible();
    await expect(
      drawer.getByRole("heading", { name: HOST_IAM, level: 1 }),
    ).toBeVisible();
    const ddnsHistoryItem = drawer
      .locator("ol > li")
      .filter({ hasText: "198.51.100.71" })
      .first();
    await expect(ddnsHistoryItem).toContainText("DDNS");
    await expect(ddnsHistoryItem).toContainText(DDNS_DOMAIN);
    await expect(ddnsHistoryItem).toContainText("200 OK");
    await drawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(drawer).toHaveCount(0);
    await expect(page.locator("dialog.who-drawer")).toBeHidden();

    // Edit DDNS TTL to 300 and trigger Sync
    await ddnsRow.getByRole("button", { name: `Edit ${DDNS_DOMAIN}` }).click();
    await expect(ddnsDialog).toBeVisible();
    await ddnsDialog.getByLabel(/TTL \(seconds\)/i).fill("300");
    await ddnsDialog.getByRole("button", { name: "Save Changes" }).click();
    await expect(ddnsDialog).toBeHidden();
    await expect(ddnsRow.locator('td[data-col="Type & TTL"]')).toContainText("300s");

    await resetMockSink();
    await ddnsRow.getByRole("button", { name: `Sync ${DDNS_DOMAIN}` }).click();
    const ttlSyncReq = await waitForSinkRequest(
      (entry) =>
        entry.path === "/2013-04-01/hostedzone/Z1E2EZONE/rrset" &&
        entry.body.includes("<TTL>300</TTL>"),
      { kind: "ddns", timeoutMs: 10_000 },
    );
    expect(ttlSyncReq.body).toContain("<Value>198.51.100.71</Value>");

    // Pause DDNS rule -> verify zero deliveries while paused
    const ddnsSwitch = ddnsRow.getByRole("switch", {
      name: `DDNS rule for ${DDNS_DOMAIN}`,
    });
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.request().method() === "PUT" &&
          res.url().includes("/who/api/v1/ddns/") &&
          res.status() === 200,
      ),
      ddnsSwitch.click(),
    ]);
    await expect(ddnsSwitch).toHaveAttribute("aria-checked", "false");

    await resetMockSink();
    const pausedDdnsIam = await rawAppFetch("GET", `/iam/${HOST_IAM}/198.51.100.72`);
    expect(pausedDdnsIam.status).toBe(200);
    await page.waitForTimeout(800);
    expect(await getSinkRequests("ddns")).toEqual([]);

    // Edit zoneId to FAILZONE, re-enable, Sync -> verify 400 error badge
    await ddnsRow.getByRole("button", { name: `Edit ${DDNS_DOMAIN}` }).click();
    await expect(ddnsDialog).toBeVisible();
    await ddnsDialog.getByLabel(/Hosted Zone ID/i).fill("FAILZONE");
    await ddnsDialog.getByRole("switch", { name: "Enable DDNS rule" }).click();
    await ddnsDialog.getByRole("button", { name: "Save Changes" }).click();
    await expect(ddnsDialog).toBeHidden();
    await expect(ddnsSwitch).toHaveAttribute("aria-checked", "true");

    await ddnsRow.getByRole("button", { name: `Sync ${DDNS_DOMAIN}` }).click();
    await expect(ddnsRow.locator('td[data-col="Last Delivery"]')).toContainText(
      "400 Error",
    );

    // Delete DDNS rule, then delete secret cleanly in Settings
    await ddnsRow.getByRole("button", { name: `Delete ${DDNS_DOMAIN}` }).click();
    const ddnsDelConfirm = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", {
        name: `Delete DDNS rule for ${DDNS_DOMAIN}?`,
        level: 1,
      }),
    });
    await expect(ddnsDelConfirm).toBeVisible();
    await ddnsDelConfirm.getByRole("button", { name: "Delete Rule" }).click();
    await expect(ddnsDelConfirm).toBeHidden();
    await expect(ddnsRow).toHaveCount(0);

    await page.goto("/who/#/settings/secrets");
    await expect(secretRow).toContainText("Unused");
    await expect(secretDeleteBtn).toBeEnabled();
    await secretDeleteBtn.click();
    const secDelConfirm = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", {
        name: `Delete secret "${SECRET_NAME}"?`,
        level: 1,
      }),
    });
    await expect(secDelConfirm).toBeVisible();
    await secDelConfirm.getByRole("button", { name: "Delete Secret" }).click();
    await expect(secDelConfirm).toBeHidden();
    await expect(secretRow).toHaveCount(0);

    // =========================================================================
    // 2. Webhooks CRUD & Live Delivery Side Effects
    // =========================================================================
    await page.goto("/who/#/webhooks");
    await expect(page.locator("#main header h1")).toHaveText("Webhooks");

    await page.getByRole("button", { name: "New Webhook" }).click();
    const webhookDialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: /Webhook/i, level: 1 }),
    });
    await expect(webhookDialog).toBeVisible();

    await webhookDialog.getByLabel(/IAM Host Record/i).fill(HOST_IAM);
    await webhookDialog.getByLabel("Method").selectOption("POST");
    await webhookDialog.getByLabel(/Destination URL/i).fill(HOOK_OK_URL);
    await webhookDialog.getByRole("button", { name: "Add Header" }).click();
    await webhookDialog.getByLabel("Header 1 name").fill("X-E2E-Hook");
    await webhookDialog.getByLabel("Header 1 value").fill("secret-val");
    await webhookDialog.getByRole("button", { name: "Create Webhook" }).click();
    await expect(webhookDialog).toBeHidden();

    const hookRow = page.locator("tbody tr", { hasText: HOOK_OK_URL });
    await expect(hookRow).toBeVisible();
    await expect(hookRow.locator('td[data-col="Headers"]')).toContainText("1 header");

    await resetMockSink();
    const hookIamRes = await rawAppFetch("GET", `/iam/${HOST_IAM}/198.51.100.73`);
    expect(hookIamRes.status).toBe(200);

    const hookReq = await waitForSinkRequest(
      (entry) =>
        entry.path === "/hook/e2e" && entry.body.includes("198.51.100.73"),
      { kind: "webhook", timeoutMs: 10_000 },
    );
    expect(hookReq.method).toBe("POST");
    expect(hookReq.headers["x-e2e-hook"]).toBe("secret-val");
    const hookPayload = JSON.parse(hookReq.body);
    expect(hookPayload).toMatchObject({
      iam: HOST_IAM,
      ip: "198.51.100.73",
      timestamp: expect.any(String),
    });
    expect(Number.isNaN(Date.parse(hookPayload.timestamp))).toBe(false);

    await expect
      .poll(
        async () => {
          await page.getByRole("button", { name: "Refresh" }).click();
          return await hookRow.locator('td[data-col="Last Delivery"]').textContent();
        },
        { timeout: 10_000, intervals: [300] },
      )
      .toContain("200 OK");

    await hookRow.getByRole("button", { name: HOST_IAM, exact: true }).click();
    await expect(drawer).toBeVisible();
    const hookHistoryItem = drawer
      .locator("ol > li")
      .filter({ hasText: "198.51.100.73" })
      .first();
    await expect(hookHistoryItem).toContainText("Webhook");
    await expect(hookHistoryItem).toContainText(HOOK_OK_URL);
    await expect(hookHistoryItem).toContainText("200 OK");
    await drawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(drawer).toHaveCount(0);
    await expect(page.locator("dialog.who-drawer")).toBeHidden();

    // Exercise row Test button
    await resetMockSink();
    await hookRow.getByRole("button", { name: `Test ${HOOK_OK_URL}` }).click();
    const testHookReq = await waitForSinkRequest(
      (entry) =>
        entry.path === "/hook/e2e" && entry.body.includes("198.51.100.73"),
      { kind: "webhook", timeoutMs: 10_000 },
    );
    expect(testHookReq.headers["x-e2e-hook"]).toBe("secret-val");

    // Pause webhook -> update IP (keep .74 unused for Touch Files) -> assert 0 deliveries
    const hookSwitch = hookRow.getByRole("switch", {
      name: `Webhook to ${HOOK_OK_URL}`,
    });
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.request().method() === "PUT" &&
          res.url().includes("/who/api/v1/webhooks/") &&
          res.status() === 200,
      ),
      hookSwitch.click(),
    ]);
    await expect(hookSwitch).toHaveAttribute("aria-checked", "false");

    await resetMockSink();
    const pausedHookIam = await rawAppFetch("GET", `/iam/${HOST_IAM}/198.51.100.83`);
    expect(pausedHookIam.status).toBe(200);
    await page.waitForTimeout(800);
    expect(await getSinkRequests("webhook")).toEqual([]);

    // Edit URL to /hook/fail, re-enable, Test -> verify 500 error badge
    await hookRow.getByRole("button", { name: `Edit ${HOOK_OK_URL}` }).click();
    await expect(webhookDialog).toBeVisible();
    await webhookDialog.getByLabel(/Destination URL/i).fill(HOOK_FAIL_URL);
    await webhookDialog.getByRole("switch", { name: "Enable webhook" }).click();
    await webhookDialog.getByRole("button", { name: "Save Changes" }).click();
    await expect(webhookDialog).toBeHidden();

    const failHookRow = page.locator("tbody tr", { hasText: HOOK_FAIL_URL });
    await expect(failHookRow).toBeVisible();
    await failHookRow.getByRole("button", { name: `Test ${HOOK_FAIL_URL}` }).click();
    await expect(failHookRow.locator('td[data-col="Last Delivery"]')).toContainText(
      "500 Error",
    );

    await failHookRow.getByRole("button", { name: `Delete ${HOOK_FAIL_URL}` }).click();
    const hookDelConfirm = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: "Delete webhook?", level: 1 }),
    });
    await expect(hookDelConfirm).toBeVisible();
    await hookDelConfirm.getByRole("button", { name: "Delete Webhook" }).click();
    await expect(hookDelConfirm).toBeHidden();
    await expect(failHookRow).toHaveCount(0);

    // =========================================================================
    // 3. Touch Files CRUD & Live Disk JSON Output
    // =========================================================================
    await page.goto("/who/#/touch");
    await expect(page.locator("#main header h1")).toHaveText("Touch Files");

    await page.getByRole("button", { name: "New Touch File" }).click();
    const touchDialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: /Touch File/i, level: 1 }),
    });
    await expect(touchDialog).toBeVisible();

    await touchDialog.getByLabel(/IAM Record or Alias/i).fill(ALIAS_IAM);
    await touchDialog.getByLabel(/Destination File Path/i).fill(TOUCH_PATH_1);
    await touchDialog.getByRole("button", { name: "Create Touch File" }).click();
    await expect(touchDialog).toBeHidden();

    const touchRow1 = page.locator("tbody tr", { hasText: TOUCH_PATH_1 });
    await expect(touchRow1).toBeVisible();

    const touchIamRes = await rawAppFetch("GET", `/iam/${HOST_IAM}/198.51.100.74`);
    expect(touchIamRes.status).toBe(200);

    await expect
      .poll(async () => await readTouchFile(TOUCH_FILE_1), {
        timeout: 10_000,
        intervals: [150],
      })
      .toMatchObject({
        iam: ALIAS_IAM,
        ip: ["198.51.100.74"],
        last_update: expect.any(Number),
      });
    const written1 = await readTouchFile(TOUCH_FILE_1);
    expect(written1.last_update).toBeGreaterThan(0);

    await page.getByRole("button", { name: "Refresh" }).click();
    await touchRow1
      .getByRole("button", { name: `Preview JSON for ${TOUCH_PATH_1}` })
      .click();
    const previewDialog = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: "Live TouchRecord Preview", level: 1 }),
    });
    await expect(previewDialog).toBeVisible();
    await expect(previewDialog.locator("pre")).toContainText(ALIAS_IAM);
    await expect(previewDialog.locator("pre")).toContainText("198.51.100.74");
    await previewDialog.getByRole("button", { name: "Done" }).click();
    await expect(previewDialog).toBeHidden();

    // Edit touch path to v2 and click Write Now
    await touchRow1.getByRole("button", { name: `Edit ${TOUCH_PATH_1}` }).click();
    await expect(touchDialog).toBeVisible();
    await touchDialog.getByLabel(/Destination File Path/i).fill(TOUCH_PATH_2);
    await touchDialog.getByRole("button", { name: "Save Changes" }).click();
    await expect(touchDialog).toBeHidden();

    const touchRow2 = page.locator("tbody tr", { hasText: TOUCH_PATH_2 });
    await expect(touchRow2).toBeVisible();
    await touchRow2
      .getByRole("button", { name: `Write Now ${TOUCH_PATH_2}` })
      .click();

    await expect
      .poll(async () => await readTouchFile(TOUCH_FILE_2), {
        timeout: 10_000,
        intervals: [150],
      })
      .toMatchObject({
        iam: ALIAS_IAM,
        ip: ["198.51.100.74"],
        last_update: expect.any(Number),
      });

    // Pause touch rule -> update IP -> assert v2 JSON file retains old IP
    const touchSwitch = touchRow2.getByRole("switch", {
      name: `Touch file ${TOUCH_PATH_2}`,
    });
    await Promise.all([
      page.waitForResponse(
        (res) =>
          res.request().method() === "PUT" &&
          res.url().includes("/who/api/v1/touch/") &&
          res.status() === 200,
      ),
      touchSwitch.click(),
    ]);
    await expect(touchSwitch).toHaveAttribute("aria-checked", "false");

    const pausedTouchIam = await rawAppFetch("GET", `/iam/${HOST_IAM}/198.51.100.75`);
    expect(pausedTouchIam.status).toBe(200);
    await page.waitForTimeout(800);
    const v2AfterPause = await readTouchFile(TOUCH_FILE_2);
    expect(v2AfterPause?.ip).toEqual(["198.51.100.74"]);

    // Delete touch rule
    await touchRow2.getByRole("button", { name: `Delete ${TOUCH_PATH_2}` }).click();
    const touchDelConfirm = page.locator("dialog[open]").filter({
      has: page.getByRole("heading", { name: "Delete touch file rule?", level: 1 }),
    });
    await expect(touchDelConfirm).toBeVisible();
    await touchDelConfirm.getByRole("button", { name: "Delete Rule" }).click();
    await expect(touchDelConfirm).toBeHidden();
    await expect(touchRow2).toHaveCount(0);

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });
});
