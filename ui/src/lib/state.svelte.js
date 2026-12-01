import {
  fetchAuthStatus,
  logoutRequest,
  setUnauthorizedHandler,
} from "./api.js";
import {
  createAuthGateRedirector,
  resolveAuthErrorCode,
} from "./authRedirect.js";
import { normalizeLegacyRoute, parseRouteHash } from "./filterQuery.js";

export const NAV_ITEMS = [
  {
    id: "overview",
    label: "Overview",
    icon: "dashboard",
    chord: "o",
    group: "monitor",
    description: "Real-time record status, 24-hour request volume, and side-effect health.",
  },
  {
    id: "records",
    label: "Records",
    icon: "globe",
    chord: "r",
    group: "monitor",
    description: "Manage persisted IAM hosts, multi-record aliases, ephemeral entries, and bearer tokens.",
  },
  {
    id: "ddns",
    label: "DDNS",
    icon: "share",
    chord: "d",
    group: "automate",
    description: "Dynamic DNS rules automatically triggered on IP changes.",
  },
  {
    id: "webhooks",
    label: "Webhooks",
    icon: "webhook",
    chord: "w",
    group: "automate",
    description: "Outbound HTTP webhook notifications triggered on IP changes.",
  },
  {
    id: "touch",
    label: "Touch Files",
    icon: "file",
    chord: "t",
    group: "automate",
    description: "Local JSON mirror files written atomically when records or aliases change.",
  },
  {
    id: "access",
    label: "Access Log",
    icon: "activity",
    chord: "e",
    group: "observe",
    description: "Searchable HTTP request log across /whoami, /iam, and /whois endpoints.",
  },
  {
    id: "history",
    label: "IP History",
    icon: "history",
    chord: "h",
    group: "observe",
    description: "Global timeline of IP transitions across all records and aliases.",
  },
  {
    id: "deliveries",
    label: "Delivery Log",
    icon: "bolt",
    chord: "l",
    group: "observe",
    description: "DDNS, webhook, and touch-file delivery outcomes and diagnostics.",
  },
  {
    id: "audit",
    label: "Audit Log",
    icon: "shield",
    chord: "a",
    group: "observe",
    description: "Administrative mutations, token rotations, backups, and OIDC sign-in events.",
  },
  {
    id: "settings",
    label: "Settings",
    icon: "settings",
    chord: "s",
    group: "system",
    description: "Provider secrets, retention policies, active sessions, and backups.",
  },
];

const VALID_VIEWS = new Set(NAV_ITEMS.map((item) => item.id));

export const CHORD_MAP = Object.fromEntries(
  NAV_ITEMS.map((item) => [item.chord, item.id]),
);

const AUTH_ERROR_MESSAGES = {
  access_denied:
    "Access denied: your OIDC account is not on the administrator allowlist or its email is unverified.",
  invalid_state:
    "Sign-in expired or state verification failed. Start a fresh OIDC login to continue.",
  auth_failed:
    "Authentication failed while communicating with your OIDC identity provider.",
  session_revoked:
    "Your admin session is no longer valid or your account was removed from the allowlist. Sign in again to continue.",
};

export const app = $state({
  ready: false,
  oidcEnabled: true,
  authenticated: false,
  user: null,
  authError: "",
  route: { view: "overview", sub: null, query: {}, queryString: "" },
  sidebarOpen: true,
  mobileMenuOpen: false,
  theme: "system",
  resolvedTheme: "light",
  chord: null,
  focusHeading: false,
  drawerIam: null,
  createRecordOpen: false,
  dataVersion: 0,
});

const redirectToAuthGate = createAuthGateRedirector();
let signingOut = false;

setUnauthorizedHandler((status, data) => {
  if (signingOut) return;
  const wasAuthenticated = app.authenticated;
  const authErrorCode = resolveAuthErrorCode(status, wasAuthenticated);
  app.authenticated = false;
  app.user = null;
  app.drawerIam = null;
  if (status === 403 && data?.error) {
    app.authError = data.error;
  } else if (authErrorCode && !app.authError) {
    app.authError = AUTH_ERROR_MESSAGES[authErrorCode] || data?.error || "";
  }
  redirectToAuthGate(authErrorCode);
});

export function bumpDataVersion() {
  app.dataVersion += 1;
}

function systemPrefersDark() {
  return (
    typeof window !== "undefined" &&
    window.matchMedia("(prefers-color-scheme: dark)").matches
  );
}

function readStoredTheme() {
  try {
    const v = localStorage.getItem("who_theme");
    if (v === "light" || v === "dark") return v;
  } catch {}
  return "system";
}

function applyThemeState(pref) {
  app.theme = pref;
  const isDark = pref === "dark" || (pref === "system" && systemPrefersDark());
  app.resolvedTheme = isDark ? "dark" : "light";
  if (typeof document !== "undefined") {
    const meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) {
      meta.content = pref === "system" ? "light dark" : pref;
    }
    document.documentElement.classList.toggle("dark", isDark);
  }
}

// Two-state space-constrained toggle per modern-web-guidance `dark-mode-toggle`:
// flips the currently rendered scheme; if the target matches the OS preference,
// clears the stored override so future OS schedule changes are respected.
export function toggleTheme() {
  const target = app.resolvedTheme === "dark" ? "light" : "dark";
  const sys = systemPrefersDark() ? "dark" : "light";
  const nextPref = target === sys ? "system" : target;
  setTheme(nextPref);
}

export function setTheme(pref) {
  const normalized = pref === "light" || pref === "dark" ? pref : "system";
  try {
    if (normalized === "system") {
      localStorage.removeItem("who_theme");
    } else {
      localStorage.setItem("who_theme", normalized);
    }
  } catch {}
  applyThemeState(normalized);
}

export function parseHash() {
  if (typeof location === "undefined") {
    return { view: "overview", sub: null, query: {}, queryString: "" };
  }
  const raw = location.hash.replace(/^#\/?/, "");
  const first = raw.split("?")[0].split("/")[0] ?? "";
  const parsed = parseRouteHash(location.hash, VALID_VIEWS);
  const canonicalHash = `#/${parsed.view}${parsed.sub ? `/${encodeURIComponent(parsed.sub)}` : ""}${parsed.queryString ? `?${parsed.queryString}` : ""}`;
  if (
    first.trim().toLowerCase() === "integrations" &&
    typeof history !== "undefined" &&
    location.hash !== canonicalHash
  ) {
    history.replaceState(null, "", canonicalHash);
  }
  return parsed;
}

export function navigate(target) {
  const next = typeof target === "string" ? { view: target } : target;
  const normalized = normalizeLegacyRoute(next?.view, next?.sub, VALID_VIEWS);
  const sp = new URLSearchParams();
  if (next?.query && typeof next.query === "object") {
    for (const [k, v] of Object.entries(next.query)) {
      if (v !== undefined && v !== null && v !== "") {
        sp.set(k, String(v));
      }
    }
  }
  const queryStr = sp.toString();
  const hash = `#/${normalized.view}${normalized.sub ? `/${encodeURIComponent(normalized.sub)}` : ""}${queryStr ? `?${queryStr}` : ""}`;
  if (typeof location !== "undefined" && location.hash !== hash) {
    history.pushState(null, "", hash);
  }
  app.focusHeading = true;
  app.mobileMenuOpen = false;
  app.route = parseHash();
  document.getElementById("main")?.scrollTo({ top: 0 });
}

export function openRecordDrawer(iam) {
  if (!iam) return;
  app.drawerIam = iam;
}

export function closeRecordDrawer() {
  app.drawerIam = null;
}

function consumeAuthErrorFromQuery() {
  if (typeof window === "undefined") return;
  const params = new URLSearchParams(window.location.search);
  const code = params.get("auth_error");
  if (!code) return;
  app.authError =
    AUTH_ERROR_MESSAGES[code] || `Authentication error: ${code}`;
  params.delete("auth_error");
  const cleanSearch = params.toString();
  const nextUrl =
    window.location.pathname +
    (cleanSearch ? `?${cleanSearch}` : "") +
    window.location.hash;
  history.replaceState(null, "", nextUrl);
}

export async function refreshAuth() {
  try {
    const status = await fetchAuthStatus();
    app.oidcEnabled = Boolean(status.oidcEnabled);
    app.authenticated = Boolean(status.authenticated);
    app.user = status.user ?? null;
    if (app.authenticated) {
      app.authError = "";
    }
  } catch (err) {
    app.authError =
      err?.message || "Unable to reach the server authentication endpoint.";
  } finally {
    app.ready = true;
  }
}

export async function signOut() {
  signingOut = true;
  try {
    await logoutRequest();
  } catch {}
  app.authenticated = false;
  app.user = null;
  app.drawerIam = null;
  app.authError = "";
  try {
    redirectToAuthGate("");
  } finally {
    signingOut = false;
  }
}

let initialized = false;

export async function initApp() {
  if (initialized) return;
  initialized = true;

  applyThemeState(readStoredTheme());

  if (typeof window !== "undefined") {
    const mql = window.matchMedia("(prefers-color-scheme: dark)");
    mql.addEventListener("change", () => {
      if (app.theme === "system") {
        applyThemeState("system");
      }
    });
    window.addEventListener("storage", (e) => {
      if (e.key === "who_theme") {
        applyThemeState(readStoredTheme());
      }
    });
    window.addEventListener("hashchange", () => {
      app.route = parseHash();
    });
    window.addEventListener("popstate", () => {
      app.focusHeading = true;
      app.route = parseHash();
    });
  }

  consumeAuthErrorFromQuery();
  app.route = parseHash();
  if (!location.hash || location.hash === "#" || location.hash === "#/") {
    history.replaceState(null, "", "#/overview");
    app.route = { view: "overview", sub: null, query: {}, queryString: "" };
  }

  await refreshAuth();
}
