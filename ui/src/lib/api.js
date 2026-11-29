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

  if (res.status === 401) {
    unauthorizedHandler?.();
    throw new ApiError(
      data?.error || "Your session has expired. Sign in again.",
      401,
      data,
    );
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

export const backupExportHref = (includeSecrets = false) =>
  url(`api/v1/backup/export${qs({ include_secrets: includeSecrets ? "true" : "false" })}`);

export const importBackup = (mode, payload) =>
  api("POST", `/backup/import${qs({ mode })}`, payload);
