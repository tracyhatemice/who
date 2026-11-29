import { url } from "./api.js";

/**
 * Determine the `?auth_error=` query code for an unauthorized API response.
 * Allowlist denials (403) and expired/revoked sessions (401 after an active
 * authenticated session) both map to `"session_revoked"`.
 *
 * @param {number} status
 * @param {boolean} wasAuthenticated
 * @returns {string}
 */
export function resolveAuthErrorCode(status, wasAuthenticated) {
  if (status === 403) return "session_revoked";
  if (status === 401 && wasAuthenticated) return "session_revoked";
  return "";
}

/**
 * Format the relative query target passed to `url(...)` for the auth gate.
 *
 * @param {string} [authErrorCode]
 * @returns {string}
 */
export function buildAuthGateTarget(authErrorCode = "") {
  const code = String(authErrorCode ?? "").trim();
  return code ? `?auth_error=${encodeURIComponent(code)}` : "";
}

/**
 * Resolve the full auth-gate navigation URL against the app's base URI.
 *
 * @param {string} [authErrorCode]
 * @param {(path: string) => string} [resolveUrl]
 * @returns {string}
 */
export function buildAuthGateUrl(authErrorCode = "", resolveUrl = url) {
  return resolveUrl(buildAuthGateTarget(authErrorCode));
}

/**
 * Create a one-shot auth-gate redirector so concurrent 403/401 responses from
 * parallel fetches cannot clobber the initial redirect URL.
 *
 * @param {object} [opts]
 * @param {() => boolean} [opts.isDev]
 * @param {() => boolean} [opts.hasWindow]
 * @param {(target: string) => void} [opts.assign]
 * @param {(path: string) => string} [opts.resolveUrl]
 * @returns {(authErrorCode?: string) => boolean}
 */
export function createAuthGateRedirector({
  isDev = () => Boolean(import.meta.env?.DEV),
  hasWindow = () => typeof window !== "undefined",
  assign = (target) => window.location.assign(target),
  resolveUrl = url,
} = {}) {
  let redirecting = false;

  return function redirectToAuthGate(authErrorCode = "") {
    if (!hasWindow() || isDev()) return false;
    if (redirecting) return false;
    redirecting = true;
    assign(buildAuthGateUrl(authErrorCode, resolveUrl));
    return true;
  };
}
