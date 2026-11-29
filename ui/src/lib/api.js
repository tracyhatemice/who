// Resolve all relative URLs against document.baseURI so the SPA works identically
// whether mounted at "/" or under a WHO_BASE_PATH prefix (e.g. "/who/").
const root = () => new URL("./", document.baseURI);

export const url = (path) =>
  new URL(String(path).replace(/^\/+/, ""), root()).toString();

export const baseUrl = () => root().toString().replace(/\/+$/, "");

export const basePath = () => {
  const p = root().pathname.replace(/\/+$/, "");
  return p || "/";
};

export function qs(params = {}) {
  const sp = new URLSearchParams();
  for (const [key, val] of Object.entries(params)) {
    if (val === undefined || val === null || val === "") continue;
    if (Array.isArray(val)) {
      for (const item of val) {
        if (item !== undefined && item !== null && item !== "") {
          sp.append(key, String(item));
        }
      }
    } else {
      sp.set(key, String(val));
    }
  }
  const str = sp.toString();
  return str ? `?${str}` : "";
}

export class ApiError extends Error {
  constructor(message, status, data = null) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.data = data;
  }
}

let unauthorizedHandler = null;

export function setUnauthorizedHandler(fn) {
  unauthorizedHandler = fn;
}

const MUTATING_METHODS = new Set(["POST", "PUT", "DELETE", "PATCH"]);

function isUnauthorizedResponse(status, data) {
  if (status === 401) return true;
  if (status !== 403) return false;
  const msg = typeof data?.error === "string" ? data.error.toLowerCase() : "";
  return (
    msg.includes("not permitted by allowlist") ||
    msg.includes("no longer authorized")
  );
}

function throwUnauthorizedError(status, data) {
  unauthorizedHandler?.(status, data);
  throw new ApiError(
    data?.error ||
      (status === 403
        ? "Your account is not permitted by the administrator allowlist."
        : "Your session has expired. Sign in again."),
    status,
    data,
  );
}

export function parseContentDispositionFilename(
  header,
  fallback = "who-backup.json",
) {
  const raw = String(header ?? "");
  if (!raw) return fallback;

  const utfMatch = /filename\*\s*=\s*(?:UTF-8''|utf-8'')([^;\r\n]+)/i.exec(raw);
  if (utfMatch?.[1]) {
    try {
      const decoded = decodeURIComponent(
        utfMatch[1].trim().replace(/^["']|["']$/g, ""),
      );
      const base = decoded.split(/[\\/]/).pop()?.trim();
      if (base) return base;
    } catch {}
  }

  const plainMatch = /filename\s*=\s*(?:"([^"\r\n]+)"|([^;\r\n]+))/i.exec(raw);
  const candidate = (plainMatch?.[1] ?? plainMatch?.[2] ?? "")
    .trim()
    .replace(/^["']|["']$/g, "");
  const base = candidate.split(/[\\/]/).pop()?.trim();
  return base || fallback;
}

export async function fetchAuthStatus() {
  const res = await fetch(url("auth/status"), {
    method: "GET",
    credentials: "same-origin",
    cache: "no-store",
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new ApiError(
      data?.error || `Failed to check auth status (${res.status})`,
      res.status,
      data,
    );
  }
  return data;
}

export function loginHref() {
  return url("auth/oidc/login");
}

export async function logoutRequest() {
  const res = await fetch(url("auth/logout"), {
    method: "POST",
    credentials: "same-origin",
    headers: { "X-Who-CSRF": "1" },
  });
  return res.json().catch(() => ({ ok: res.ok }));
}

export async function api(method, path, body) {
  const upper = String(method || "GET").toUpperCase();
  const headers = {};
  if (MUTATING_METHODS.has(upper)) {
    headers["X-Who-CSRF"] = "1";
  }
  const opts = {
    method: upper,
    credentials: "same-origin",
    headers,
  };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }

  const clean = String(path).replace(/^\/+/, "");
  const res = await fetch(url(`api/v1/${clean}`), opts);
  const data = await res.json().catch(() => null);

  if (isUnauthorizedResponse(res.status, data)) {
    throwUnauthorizedError(res.status, data);
  }
  if (!res.ok) {
    throw new ApiError(
      data?.error || `Request failed (${res.status})`,
      res.status,
      data,
    );
  }
  return data;
}

// Endpoint helpers matching Task 7 DTO contracts
export const getOverview = (sinceMs) =>
  api("GET", `/overview${qs({ since: sinceMs })}`);

export const listRecords = () => api("GET", "/records");

export const createRecord = (payload) => api("POST", "/records", payload);

export const updateRecord = (iam, payload) =>
  api("PUT", `/records/${encodeURIComponent(iam)}`, payload);

export const deleteRecord = (iam) =>
  api("DELETE", `/records/${encodeURIComponent(iam)}`);

export const persistRecord = (iam) =>
  api("POST", `/records/${encodeURIComponent(iam)}/persist`);

export const rotateRecordToken = (iam) =>
  api("POST", `/records/${encodeURIComponent(iam)}/token`, { clear: false });

export const clearRecordToken = (iam) =>
  api("POST", `/records/${encodeURIComponent(iam)}/token`, { clear: true });

export const syncRecord = (iam) =>
  api("POST", `/records/${encodeURIComponent(iam)}/sync`);

export const getRecordHistory = (iam, params = {}) =>
  api("GET", `/records/${encodeURIComponent(iam)}/history${qs(params)}`);

// Shared helpers for Task 10 views
export const listSecrets = () => api("GET", "/secrets");
export const createSecret = (payload) => api("POST", "/secrets", payload);
export const updateSecret = (id, payload) =>
  api("PUT", `/secrets/${id}`, payload);
export const deleteSecret = (id) => api("DELETE", `/secrets/${id}`);

export const listDDNS = () => api("GET", "/ddns");
export const createDDNS = (payload) => api("POST", "/ddns", payload);
export const updateDDNS = (id, payload) => api("PUT", `/ddns/${id}`, payload);
export const deleteDDNS = (id) => api("DELETE", `/ddns/${id}`);
export const testDDNS = (id, payload) =>
  api("POST", `/ddns/${id}/test`, payload);

export const listWebhooks = () => api("GET", "/webhooks");
export const createWebhook = (payload) => api("POST", "/webhooks", payload);
export const updateWebhook = (id, payload) =>
  api("PUT", `/webhooks/${id}`, payload);
export const deleteWebhook = (id) => api("DELETE", `/webhooks/${id}`);
export const testWebhook = (id, payload) =>
  api("POST", `/webhooks/${id}/test`, payload);

export const listTouch = () => api("GET", "/touch");
export const createTouch = (payload) => api("POST", "/touch", payload);
export const updateTouch = (id, payload) => api("PUT", `/touch/${id}`, payload);
export const deleteTouch = (id) => api("DELETE", `/touch/${id}`);
export const writeTouchNow = (id) => api("POST", `/touch/${id}/write`);

export const listAccessLogs = (params = {}) =>
  api("GET", `/access-logs${qs(params)}`);

export const listIPHistory = (params = {}) =>
  api("GET", `/ip-history${qs(params)}`);

export const listAuditLogs = (params = {}) =>
  api("GET", `/audit-logs${qs(params)}`);

export const getSettings = () => api("GET", "/settings");
export const updateSettings = (payload) => api("PUT", "/settings", payload);
export const pruneLogsNow = () => api("POST", "/settings/prune");

export const listSessions = () => api("GET", "/sessions");
export const revokeSession = (prefix) =>
  api("DELETE", `/sessions/${encodeURIComponent(prefix)}`);

export async function exportBackup(includeSecrets = false) {
  const query = qs({ include_secrets: includeSecrets ? "true" : "false" });
  const res = await fetch(url(`api/v1/backup/export${query}`), {
    method: "GET",
    credentials: "same-origin",
    cache: "no-store",
    headers: { "X-Who-CSRF": "1" },
  });

  if (!res.ok) {
    const data = await res.json().catch(() => null);
    if (isUnauthorizedResponse(res.status, data)) {
      throwUnauthorizedError(res.status, data);
    }
    throw new ApiError(
      data?.error || `Failed to export backup (${res.status})`,
      res.status,
      data,
    );
  }

  const blob = await res.blob();
  const filename = parseContentDispositionFilename(
    res.headers.get("Content-Disposition"),
    "who-backup.json",
  );
  return { blob, filename };
}

export const backupExportHref = (includeSecrets = false) =>
  url(`api/v1/backup/export${qs({ include_secrets: includeSecrets ? "true" : "false" })}`);

export const importBackup = (mode, payload) =>
  api("POST", `/backup/import${qs({ mode })}`, payload);
