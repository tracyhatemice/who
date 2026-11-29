import fs from "node:fs";
import https from "node:https";
import path from "node:path";
import { expect } from "@playwright/test";

const E2E_ROOT = path.resolve(import.meta.dirname, "..");
const APP_HOST = "app.who.localhost";
const APP_PORT = 18443;
const APP_HOST_HEADER = `${APP_HOST}:${APP_PORT}`;
const CA_CERT_PATH = path.join(E2E_ROOT, ".generated", "certs", "ca.crt");
const MUTATING_METHODS = new Set(["POST", "PUT", "PATCH", "DELETE"]);

export const APP_URL = `https://${APP_HOST_HEADER}`;
export const AUTH_URL = `https://auth.who.localhost:${APP_PORT}`;
export const SINK_URL = "http://127.0.0.1:19999";
export const TOUCH_HOST_DIR = path.join(E2E_ROOT, ".generated", "touch");
export const ADMIN_STORAGE_STATE = path.join(E2E_ROOT, ".auth", "admin.json");

export const ADMIN_USER = Object.freeze({
  username: "admin",
  password: "AdminPass123!",
  email: "admin@who.localhost",
  displayName: "Admin User",
});

export const DENIED_USER = Object.freeze({
  username: "denied",
  password: "DeniedPass123!",
  email: "denied@who.localhost",
  displayName: "Denied User",
});

let cachedCA = null;

function loadCACert() {
  let stat;
  try {
    stat = fs.statSync(CA_CERT_PATH);
  } catch (err) {
    throw new Error(
      `E2E CA certificate not found at ${CA_CERT_PATH}; run e2e/scripts/prepare.mjs or start the Compose stack first (${err.message})`,
    );
  }
  if (!cachedCA || cachedCA.mtimeMs !== stat.mtimeMs) {
    cachedCA = {
      mtimeMs: stat.mtimeMs,
      pem: fs.readFileSync(CA_CERT_PATH),
    };
  }
  return cachedCA.pem;
}

function hasHeader(headers, targetLower) {
  return Object.keys(headers).some((k) => k.toLowerCase() === targetLower);
}

function normalizeAppPath(rawPath) {
  const value = String(rawPath || "/");
  if (/^https?:\/\//i.test(value)) {
    const parsed = new URL(value);
    return `${parsed.pathname}${parsed.search}`;
  }
  return value.startsWith("/") ? value : `/${value}`;
}

function normalizeAdminApiPath(rawPath) {
  const normalized = normalizeAppPath(rawPath);
  if (normalized === "/who/api/v1" || normalized.startsWith("/who/api/v1/") || normalized.startsWith("/who/api/v1?")) {
    return normalized;
  }
  if (normalized === "/api/v1" || normalized.startsWith("/api/v1/") || normalized.startsWith("/api/v1?")) {
    return `/who${normalized}`;
  }
  return `/who/api/v1/${normalized.replace(/^\/+/, "")}`;
}

function cookieMatchesHost(cookieDomain, host) {
  const cleanDomain = String(cookieDomain || "").toLowerCase();
  const cleanHost = host.toLowerCase();
  if (!cleanDomain) return false;
  if (cleanDomain.startsWith(".")) {
    return cleanHost === cleanDomain.slice(1) || cleanHost.endsWith(cleanDomain);
  }
  return cleanHost === cleanDomain;
}

function readAdminCookieHeader(urlPath = "/who/") {
  let raw;
  try {
    raw = fs.readFileSync(ADMIN_STORAGE_STATE, "utf8");
  } catch (err) {
    throw new Error(
      `Admin storageState not found at ${ADMIN_STORAGE_STATE}; run the Playwright setup project first (${err.message})`,
    );
  }

  const state = JSON.parse(raw);
  const nowSec = Date.now() / 1000;
  const pathOnly = normalizeAppPath(urlPath).split("?")[0];
  const matching = (state.cookies || []).filter((cookie) => {
    if (!cookieMatchesHost(cookie.domain, APP_HOST)) return false;
    if (cookie.expires && cookie.expires !== -1 && cookie.expires <= nowSec) return false;
    const cookiePath = cookie.path || "/";
    return pathOnly.startsWith(cookiePath);
  });

  if (!matching.some((cookie) => cookie.name === "who_session" && cookie.value)) {
    throw new Error(
      `No active who_session cookie found for ${pathOnly} in ${ADMIN_STORAGE_STATE}`,
    );
  }

  return matching.map((cookie) => `${cookie.name}=${cookie.value}`).join("; ");
}

function tryParseJSON(text) {
  if (!text) return null;
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
}

/**
 * Issue a raw HTTPS request directly to Traefik on 127.0.0.1:18443 using SNI
 * `app.who.localhost` and the generated E2E CA, bypassing Node DNS lookup for
 * `*.who.localhost` (which fails on WSL2 without nss-myhostname).
 *
 * @param {string} method
 * @param {string} urlPath
 * @param {object} [options]
 * @param {unknown} [options.body]
 * @param {Record<string, string>} [options.headers]
 * @param {string} [options.cookieHeader]
 * @param {boolean} [options.useAdminAuth]
 * @returns {Promise<{
 *   status: number,
 *   ok: boolean,
 *   headers: import("node:http").IncomingHttpHeaders,
 *   text: string,
 *   data: any,
 *   json: () => any,
 * }>}
 */
export async function rawAppFetch(method, urlPath, options = {}) {
  const {
    body,
    headers = {},
    cookieHeader,
    useAdminAuth = false,
  } = options;

  const upperMethod = String(method || "GET").toUpperCase();
  const requestPath = normalizeAppPath(urlPath);
  const reqHeaders = {};

  for (const [key, value] of Object.entries(headers)) {
    if (value !== undefined && value !== null) {
      reqHeaders[key] = String(value);
    }
  }
  if (!hasHeader(reqHeaders, "host")) {
    reqHeaders.Host = APP_HOST_HEADER;
  }
  if (cookieHeader) {
    reqHeaders.Cookie = cookieHeader;
  } else if (useAdminAuth && !hasHeader(reqHeaders, "cookie")) {
    reqHeaders.Cookie = readAdminCookieHeader(requestPath);
  }

  let payloadBuffer = null;
  if (body !== undefined && body !== null) {
    if (Buffer.isBuffer(body)) {
      payloadBuffer = body;
    } else if (typeof body === "string") {
      payloadBuffer = Buffer.from(body, "utf8");
    } else {
      payloadBuffer = Buffer.from(JSON.stringify(body), "utf8");
      if (!hasHeader(reqHeaders, "content-type")) {
        reqHeaders["Content-Type"] = "application/json";
      }
    }
    if (!hasHeader(reqHeaders, "content-length")) {
      reqHeaders["Content-Length"] = String(payloadBuffer.byteLength);
    }
  }

  const ca = loadCACert();

  return await new Promise((resolve, reject) => {
    const req = https.request(
      {
        host: "127.0.0.1",
        port: APP_PORT,
        servername: APP_HOST,
        ca,
        rejectUnauthorized: true,
        method: upperMethod,
        path: requestPath,
        headers: reqHeaders,
      },
      (res) => {
        const chunks = [];
        res.on("data", (chunk) => chunks.push(chunk));
        res.on("end", () => {
          const text = Buffer.concat(chunks).toString("utf8");
          const status = res.statusCode ?? 0;
          resolve({
            status,
            ok: status >= 200 && status < 300,
            headers: res.headers,
            text,
            data: tryParseJSON(text),
            json() {
              return JSON.parse(text);
            },
          });
        });
      },
    );
    req.on("error", reject);
    if (payloadBuffer) {
      req.write(payloadBuffer);
    }
    req.end();
  });
}

/**
 * Call the authenticated `/who/api/v1/*` JSON management API using the saved
 * admin session from `e2e/.auth/admin.json` by default.
 *
 * @param {string} method
 * @param {string} apiPath
 * @param {object} [options]
 * @param {unknown} [options.body]
 * @param {Record<string, string>} [options.headers]
 * @param {boolean} [options.csrf] Defaults to true on mutating methods; set explicitly for GET CSRF endpoints like `/backup/export`.
 * @param {string} [options.cookieHeader]
 * @param {boolean} [options.useAdminAuth]
 */
export async function apiFetch(method, apiPath, options = {}) {
  const {
    body,
    headers = {},
    csrf,
    cookieHeader,
    useAdminAuth = true,
  } = options;

  const upperMethod = String(method || "GET").toUpperCase();
  const mergedHeaders = { ...headers };
  const shouldSendCSRF =
    csrf === true || (csrf !== false && MUTATING_METHODS.has(upperMethod));

  if (shouldSendCSRF && !hasHeader(mergedHeaders, "x-who-csrf")) {
    mergedHeaders["X-Who-CSRF"] = "1";
  }

  return await rawAppFetch(upperMethod, normalizeAdminApiPath(apiPath), {
    body,
    headers: mergedHeaders,
    cookieHeader,
    useAdminAuth,
  });
}

/**
 * Drive a full browser OIDC login from `/who/` through Authelia 4.39 + GLAuth
 * and wait for the redirect back to `https://app.who.localhost:18443/who/...`.
 *
 * @param {import("@playwright/test").Page} page
 * @param {{ username: string, password: string }} [creds]
 */
export async function loginViaAuthelia(page, creds = ADMIN_USER) {
  await page.goto(`${APP_URL}/who/`);
  const loginLink = page.locator('a[href="./auth/oidc/login"]');
  await expect(loginLink).toBeVisible();
  await expect(loginLink).toContainText(/Continue with OIDC/i);
  await loginLink.click();

  await page.waitForURL((url) => url.origin === AUTH_URL, { timeout: 20_000 });

  const usernameField = page.locator("#username-textfield");
  const passwordField = page.locator("#password-textfield");
  const signInButton = page.locator("#sign-in-button");

  await expect(usernameField).toBeVisible();
  await usernameField.fill(creds.username);
  await passwordField.fill(creds.password);
  await signInButton.click();

  await page.waitForURL(
    (url) =>
      url.origin === APP_URL &&
      url.pathname.startsWith("/who/") &&
      !url.pathname.startsWith("/who/auth/"),
    { timeout: 20_000 },
  );
}

/**
 * Clear all captured requests on `mock-sink`.
 *
 * @returns {Promise<{ ok: boolean }>}
 */
export async function resetMockSink() {
  const res = await fetch(`${SINK_URL}/_requests`, { method: "DELETE" });
  if (!res.ok) {
    throw new Error(`Failed to reset mock-sink: HTTP ${res.status}`);
  }
  return await res.json();
}

/**
 * Fetch captured requests from `mock-sink`, optionally filtered by `"ddns"` or `"webhook"`.
 *
 * @param {"ddns" | "webhook"} [kind]
 * @returns {Promise<Array<Record<string, any>>>}
 */
export async function getSinkRequests(kind) {
  const query = kind ? `?kind=${encodeURIComponent(kind)}` : "";
  const res = await fetch(`${SINK_URL}/_requests${query}`);
  if (!res.ok) {
    throw new Error(`Failed to fetch mock-sink requests: HTTP ${res.status}`);
  }
  return await res.json();
}

/**
 * Poll `mock-sink` until a captured request matches `predicate`, returning that entry.
 *
 * @param {(entry: Record<string, any>) => boolean} predicate
 * @param {number | { kind?: "ddns" | "webhook", timeoutMs?: number, intervalMs?: number }} [optionsOrTimeout]
 * @returns {Promise<Record<string, any>>}
 */
export async function waitForSinkRequest(predicate, optionsOrTimeout = {}) {
  const {
    kind,
    timeoutMs = 10_000,
    intervalMs = 150,
  } = typeof optionsOrTimeout === "number"
    ? { timeoutMs: optionsOrTimeout }
    : optionsOrTimeout;

  let matched = null;
  await expect
    .poll(
      async () => {
        const entries = await getSinkRequests(kind);
        matched = entries.find((entry) => predicate(entry)) ?? null;
        return matched;
      },
      { timeout: timeoutMs, intervals: [intervalMs] },
    )
    .not.toBeNull();

  return matched;
}

/**
 * Read and parse a JSON touch file from `e2e/.generated/touch`.
 * Returns `null` if the file does not exist yet or is mid-write (incomplete JSON),
 * making it safe to poll directly inside Playwright `expect.poll(...)`.
 *
 * @param {string} filename
 * @returns {Promise<Record<string, any> | null>}
 */
export async function readTouchFile(filename) {
  const targetPath = path.resolve(TOUCH_HOST_DIR, filename);
  const rel = path.relative(TOUCH_HOST_DIR, targetPath);
  if (!rel || rel.startsWith("..") || path.isAbsolute(rel)) {
    throw new Error(`Refusing to read touch file outside ${TOUCH_HOST_DIR}: ${filename}`);
  }
  try {
    const content = await fs.promises.readFile(targetPath, "utf8");
    return JSON.parse(content);
  } catch (err) {
    if (err?.code === "ENOENT" || err instanceof SyntaxError) {
      return null;
    }
    throw err;
  }
}
