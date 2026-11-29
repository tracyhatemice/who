package main

import (
	"bytes"
	"html/template"
	"strings"
)

var preAuthErrorMessages = map[string]string{
	"access_denied":   "Access denied: your OIDC account is not on the administrator allowlist or its email is unverified.",
	"invalid_state":   "Sign-in expired or state verification failed. Start a fresh OIDC login to continue.",
	"auth_failed":     "Authentication failed while communicating with your OIDC identity provider.",
	"session_revoked": "Your admin session is no longer valid or your account was removed from the allowlist. Sign in again to continue.",
}

type preAuthPageData struct {
	PageTitle    string
	BasePath     string
	CallbackPath string
	OIDCEnabled  bool
	ErrorMessage string
}

var preAuthTmpl = template.Must(template.New("preauth").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <meta name="color-scheme" content="light dark" />
  <title>{{.PageTitle}}</title>
  <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%2318181b'/%3E%3Ccircle cx='16' cy='16' r='7.5' fill='none' stroke='%23fafafa' stroke-width='2.4'/%3E%3Ccircle cx='16' cy='16' r='2.6' fill='%233b82f6'/%3E%3C/svg%3E" />
  <script>
    (() => {
      let stored = null;
      try {
        const v = localStorage.getItem("who_theme");
        if (v === "light" || v === "dark") stored = v;
      } catch {}
      const meta = document.querySelector('meta[name="color-scheme"]');
      if (meta) meta.content = stored || "light dark";
      const dark = stored === "dark" || (!stored && matchMedia("(prefers-color-scheme: dark)").matches);
      document.documentElement.classList.toggle("dark", dark);
    })();
  </script>
  <style>
    :root {
      color-scheme: light dark;
      --bg: oklch(99.3% 0.001 264);
      --fg: oklch(18% 0.006 264);
      --sidebar: oklch(95.6% 0.004 264);
      --sidebar-accent: oklch(92% 0.006 264);
      --muted: oklch(95.8% 0.003 264);
      --muted-fg: oklch(46% 0.012 264);
      --faint-fg: oklch(54% 0.012 264);
      --border: oklch(90.6% 0.005 264);
      --primary: oklch(20.5% 0.006 264);
      --primary-fg: oklch(98.5% 0 0);
      --badge-blue-bg: oklch(62% 0.19 258 / 0.12);
      --badge-blue-fg: oklch(48% 0.17 258);
      --badge-amber-bg: oklch(62% 0.15 75 / 0.14);
      --badge-amber-fg: oklch(50% 0.115 75);
      --badge-red-bg: oklch(57.7% 0.245 27.325 / 0.12);
      --badge-red-fg: oklch(50% 0.21 27.3);
      --badge-red-border: oklch(57.7% 0.245 27.325 / 0.3);
      --notch-shade-1: rgb(0 0 0 / 0.05);
      --notch-shade-2: rgb(0 0 0 / 0.035);
      --notch-shade-3: rgb(0 0 0 / 0.02);
    }
    html.dark {
      --bg: oklch(22.2% 0.005 264);
      --fg: oklch(94.5% 0.004 264);
      --sidebar: oklch(18.5% 0.004 264);
      --sidebar-accent: oklch(25.5% 0.007 264);
      --muted: oklch(28% 0.008 264);
      --muted-fg: oklch(76% 0.01 264);
      --faint-fg: oklch(68% 0.01 264);
      --border: oklch(100% 0 0 / 0.1);
      --primary: oklch(94.5% 0.004 264);
      --primary-fg: oklch(18.5% 0.004 264);
      --badge-blue-bg: oklch(62% 0.19 258 / 0.22);
      --badge-blue-fg: oklch(76% 0.14 258);
      --badge-amber-bg: oklch(62% 0.15 75 / 0.22);
      --badge-amber-fg: oklch(80% 0.135 75);
      --badge-red-bg: oklch(70.4% 0.191 22.216 / 0.22);
      --badge-red-fg: oklch(78% 0.15 22.2);
      --badge-red-border: oklch(70.4% 0.191 22.216 / 0.35);
      --notch-shade-1: rgb(0 0 0 / 0.48);
      --notch-shade-2: rgb(0 0 0 / 0.4);
      --notch-shade-3: rgb(0 0 0 / 0.24);
    }
    *, *::before, *::after { box-sizing: border-box; }
    html {
      -webkit-font-smoothing: antialiased;
      -moz-osx-font-smoothing: grayscale;
    }
    body {
      margin: 0;
      min-height: 100dvh;
      background: var(--sidebar);
      color: var(--fg);
      font-family: ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
      font-size: 14px;
      line-height: 1.5;
    }
    .sr-svg { position: absolute; width: 0; height: 0; pointer-events: none; }
    .sr-only {
      position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px;
      overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; border: 0;
    }
    .theme-btn {
      position: fixed; top: 14px; right: 14px; z-index: 10;
      display: grid; place-items: center;
      width: 34px; height: 34px;
      border-radius: 8px; border: 1px solid transparent;
      background: transparent; color: var(--muted-fg);
      cursor: pointer;
    }
    .theme-btn:hover { background: var(--sidebar-accent); color: var(--fg); }
    html.dark .icon-moon { display: none; }
    html:not(.dark) .icon-sun { display: none; }
    .login-layout {
      display: grid;
      grid-template-rows: max(0px, calc((100dvh - 24rem) * 0.38)) auto 1fr;
      justify-items: center;
      min-height: 100dvh;
      padding: 40px 16px;
    }
    .card-wrap {
      grid-row: 2;
      width: 100%;
      max-width: {{if .OIDCEnabled}}24rem{{else}}30rem{{end}};
    }
    .card {
      overflow: hidden;
      border-radius: 12px;
      border: 1px solid var(--border);
      background: var(--bg);
      box-shadow: 0 0 0 1px var(--border), 0 1px 3px rgb(0 0 0 / 0.04), 0 1px 2px -1px rgb(0 0 0 / 0.03);
    }
    .card-head {
      display: flex;
      align-items: stretch;
      height: 44px;
    }
    @media (min-width: 48rem) {
      .notch-shadow { filter: url(#notch-inner); }
    }
    .brand-tab {
      position: relative;
      display: flex;
      align-items: center;
      gap: 8px;
      background: var(--sidebar);
      padding: 0 8px 0 16px;
      border-top-left-radius: 11px;
    }
    .brand-tab::after {
      content: "";
      position: absolute;
      left: 0; right: 0; bottom: 0;
      height: 1px;
      background: var(--border);
    }
    .brand-mark {
      display: grid; place-items: center;
      width: 22px; height: 22px;
      border-radius: 6px;
      background: var(--primary); color: var(--primary-fg);
    }
    .brand-name { font-size: 15px; font-weight: 600; letter-spacing: -0.015em; }
    .base-pill {
      padding: 1px 6px;
      border-radius: 4px;
      background: var(--sidebar-accent);
      color: var(--muted-fg);
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      font-size: 11px;
    }
    .notch-curve { width: 28px; height: 44px; flex-shrink: 0; }
    .head-right {
      flex: 1;
      display: flex;
      align-items: center;
      justify-content: flex-end;
      padding-right: 14px;
    }
    .tag {
      display: inline-flex; align-items: center; gap: 6px;
      padding: 2px 8px;
      border-radius: 999px;
      font-size: 11.5px; font-weight: 500; line-height: 1.3;
    }
    .tag-brand { background: var(--badge-blue-bg); color: var(--badge-blue-fg); }
    .tag-warning { background: var(--badge-amber-bg); color: var(--badge-amber-fg); }
    .tag-dot { width: 6px; height: 6px; border-radius: 999px; background: currentColor; }
    .card-body {
      display: flex;
      flex-direction: column;
      gap: 16px;
      padding: 20px;
    }
    h1 { margin: 0; font-size: 16px; font-weight: 600; letter-spacing: -0.01em; }
    .lead { margin: 4px 0 0; font-size: 13px; color: var(--muted-fg); line-height: 1.55; }
    .lock-row { display: flex; align-items: flex-start; gap: 12px; }
    .lock-icon {
      display: grid; place-items: center;
      width: 40px; height: 40px; flex-shrink: 0;
      border-radius: 10px;
      background: var(--sidebar); color: var(--muted-fg);
      border: 1px solid var(--border);
    }
    .alert {
      display: flex; align-items: flex-start; gap: 10px;
      padding: 10px 12px;
      border-radius: 8px;
      border: 1px solid var(--badge-red-border);
      background: var(--badge-red-bg);
      color: var(--badge-red-fg);
      font-size: 12.5px;
      line-height: 1.45;
    }
    .setup-box {
      display: flex; flex-direction: column; gap: 10px;
      padding: 14px;
      border-radius: 8px;
      border: 1px solid var(--border);
      background: var(--sidebar);
    }
    .setup-head {
      display: flex; align-items: center; justify-content: space-between;
      font-size: 12px; font-weight: 500;
    }
    .mono-hint {
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      font-size: 11px; color: var(--faint-fg);
    }
    pre, .cb-code {
      margin: 0;
      padding: 10px;
      border-radius: 6px;
      border: 1px solid var(--border);
      background: var(--bg);
      color: var(--fg);
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      font-size: 11.5px;
      line-height: 1.55;
      overflow-x: auto;
    }
    .cb-label { font-size: 11.5px; font-weight: 500; color: var(--muted-fg); margin-bottom: 4px; }
    .cb-code { display: block; word-break: break-all; }
    dl { margin: 2px 0 0; display: grid; gap: 6px; font-size: 11.5px; color: var(--muted-fg); }
    .dl-row { display: flex; justify-content: space-between; gap: 8px; align-items: baseline; }
    dt {
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      font-size: 11px; color: var(--fg);
    }
    dd { margin: 0; text-align: right; }
    .btn-primary {
      display: inline-flex; align-items: center; justify-content: center; gap: 8px;
      width: 100%; height: 38px; padding: 0 16px;
      border-radius: 8px;
      background: var(--primary); color: var(--primary-fg);
      font-size: 13.5px; font-weight: 500; text-decoration: none;
      box-shadow: inset 0 1px 0 #ffffff24, 0 1px 2px rgb(0 0 0 / 0.12);
      transition: filter 150ms ease;
    }
    .btn-primary:hover { filter: brightness(1.12); }
    .btn-primary:focus-visible, .theme-btn:focus-visible {
      outline: 2px solid oklch(55% 0.19 258);
      outline-offset: 2px;
    }
    .footer-meta {
      display: flex; align-items: center; justify-content: space-between;
      margin-top: 14px; padding: 0 4px;
      font-size: 12px; color: var(--muted-fg);
    }
    .footer-meta .mono-hint { font-size: 11px; }
  </style>
</head>
<body>
  <svg class="sr-svg" aria-hidden="true">
    <filter id="notch-inner" x="0" y="0" width="1" height="1.5" color-interpolation-filters="sRGB">
      <feComponentTransfer in="SourceAlpha" result="hole">
        <feFuncA type="table" tableValues="1 0" />
      </feComponentTransfer>
      <feMorphology in="SourceAlpha" operator="erode" radius="1" result="inner" />
      <feGaussianBlur in="hole" stdDeviation="0.75" />
      <feOffset dy="-0.5" result="o1" />
      <feFlood style="flood-color: var(--notch-shade-1)" />
      <feComposite in2="o1" operator="in" result="s1" />
      <feGaussianBlur in="hole" stdDeviation="3" />
      <feOffset dy="-1.5" result="o2" />
      <feFlood style="flood-color: var(--notch-shade-2)" />
      <feComposite in2="o2" operator="in" result="s2" />
      <feGaussianBlur in="hole" stdDeviation="8" />
      <feOffset dy="-4" result="o3" />
      <feFlood style="flood-color: var(--notch-shade-3)" />
      <feComposite in2="o3" operator="in" result="s3" />
      <feMerge result="all">
        <feMergeNode in="s1" />
        <feMergeNode in="s2" />
        <feMergeNode in="s3" />
      </feMerge>
      <feComposite in="all" in2="inner" operator="in" result="shade" />
      <feMerge>
        <feMergeNode in="SourceGraphic" />
        <feMergeNode in="shade" />
      </feMerge>
    </filter>
  </svg>

  <button type="button" id="theme-toggle" class="theme-btn" aria-label="Toggle color theme" title="Toggle color theme">
    <svg class="icon-sun" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="4" /><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
    </svg>
    <svg class="icon-moon" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z" />
    </svg>
    <span class="sr-only">Toggle color theme</span>
  </button>

  <main class="login-layout">
    <div class="card-wrap">
      <div class="card">
        <div class="card-head notch-shadow">
          <div class="brand-tab">
            <span class="brand-mark" aria-hidden="true">
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3">
                <circle cx="12" cy="12" r="7.5" />
                <circle cx="12" cy="12" r="2.2" fill="currentColor" stroke="none" />
              </svg>
            </span>
            <span class="brand-name">who</span>
            {{if .BasePath}}<span class="base-pill">{{.BasePath}}</span>{{end}}
          </div>
          <svg class="notch-curve" viewBox="0 0 28 44" aria-hidden="true">
            <path fill="var(--sidebar)" d="M0 0H28C21.5 0 18.6 3 17.6 8.4L14 35.6C13 41 10 44 4 44H0Z" />
            <path fill="none" stroke="var(--border)" d="M28 -1C21.8-1 19.1 3 18.1 8.5L14.5 35.5C13.5 40.8 10.3 43.5 4 43.5H0" />
          </svg>
          <div class="head-right">
            {{if .OIDCEnabled}}
              <span class="tag tag-brand">OIDC PKCE</span>
            {{else}}
              <span class="tag tag-warning"><span class="tag-dot" aria-hidden="true"></span>Locked</span>
            {{end}}
          </div>
        </div>

        <div class="card-body">
          {{if .OIDCEnabled}}
            <div>
              <h1>Sign in</h1>
              <p class="lead">Authenticate with your configured OpenID Connect provider to manage records, DDNS rules, webhooks, and logs.</p>
            </div>
            {{if .ErrorMessage}}
              <div class="alert" role="alert">
                <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" style="flex-shrink:0;margin-top:2px" aria-hidden="true">
                  <circle cx="12" cy="12" r="10" /><line x1="12" y1="8" x2="12" y2="12" /><line x1="12" y1="16" x2="12.01" y2="16" />
                </svg>
                <span>{{.ErrorMessage}}</span>
              </div>
            {{end}}
            <a class="btn-primary" href="./auth/oidc/login">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
              </svg>
              <span>Continue with OIDC</span>
            </a>
          {{else}}
            <div class="lock-row">
              <span class="lock-icon" aria-hidden="true">
                <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <rect width="18" height="11" x="3" y="11" rx="2" ry="2" /><path d="M7 11V7a5 5 0 0 1 10 0v4" />
                </svg>
              </span>
              <div>
                <h1>Admin dashboard is locked</h1>
                <p class="lead">Configure an OpenID Connect provider to enable admin sign-in and unlock the management dashboard. Public reflection endpoints continue serving traffic normally.</p>
              </div>
            </div>
            <div class="setup-box">
              <div class="setup-head">
                <span>Required environment variables</span>
                <span class="mono-hint">--oidc-*</span>
              </div>
              <pre>WHO_OIDC_ISSUER=https://idp.example.com
WHO_OIDC_CLIENT_ID=who-admin
WHO_OIDC_CLIENT_SECRET=your-client-secret
WHO_OIDC_ALLOWED_EMAILS=admin@example.com</pre>
              <div>
                <div class="cb-label">Redirect URI to register with your IdP</div>
                <code class="cb-code" id="cb-url" data-path="{{.CallbackPath}}">{{.CallbackPath}}</code>
              </div>
              <dl>
                <div class="dl-row"><dt>WHO_OIDC_ISSUER</dt><dd>Provider discovery URL (required)</dd></div>
                <div class="dl-row"><dt>WHO_OIDC_CLIENT_ID</dt><dd>OAuth2 / OIDC client ID (required)</dd></div>
                <div class="dl-row"><dt>WHO_OIDC_ALLOWED_EMAILS</dt><dd>Verified email allowlist (recommended)</dd></div>
                <div class="dl-row"><dt>WHO_OIDC_ALLOWED_SUBS</dt><dd>Subject claim allowlist (optional)</dd></div>
              </dl>
            </div>
          {{end}}
        </div>
      </div>

      <div class="footer-meta">
        <span>Self-hosted IP reflection &amp; DDNS</span>
        <span class="mono-hint">/whoami · /iam · /whois</span>
      </div>
    </div>
  </main>

  <script>
    (() => {
      const cbEl = document.getElementById("cb-url");
      if (cbEl && cbEl.dataset.path && typeof location !== "undefined") {
        cbEl.textContent = location.origin + cbEl.dataset.path;
      }
      const btn = document.getElementById("theme-toggle");
      if (!btn) return;
      btn.addEventListener("click", () => {
        const isDark = document.documentElement.classList.contains("dark");
        const target = isDark ? "light" : "dark";
        const sys = matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
        try {
          if (target === sys) localStorage.removeItem("who_theme");
          else localStorage.setItem("who_theme", target);
        } catch {}
        document.documentElement.classList.toggle("dark", target === "dark");
        const meta = document.querySelector('meta[name="color-scheme"]');
        if (meta) meta.content = target === sys ? "light dark" : target;
      });
    })();
  </script>
</body>
</html>
`))

// renderPreAuthHTML renders the self-contained Cap-styled Sign-In or OIDC setup HTML shell
// without exposing any admin JavaScript bundles, asset paths, or API routes.
func renderPreAuthHTML(basePath string, oidcEnabled bool, authError string) []byte {
	cleanBase := cleanHandlerBasePath(basePath)
	data := preAuthPageData{
		PageTitle:    "who — OIDC Setup Required",
		BasePath:     cleanBase,
		CallbackPath: cleanBase + "/auth/oidc/callback",
		OIDCEnabled:  oidcEnabled,
		ErrorMessage: resolvePreAuthError(authError),
	}
	if oidcEnabled {
		data.PageTitle = "who — Sign in"
	}

	var buf bytes.Buffer
	if err := preAuthTmpl.Execute(&buf, data); err != nil {
		return []byte("<!doctype html><title>who</title><p>Authentication required.</p>")
	}
	return buf.Bytes()
}

func resolvePreAuthError(raw string) string {
	code := strings.TrimSpace(raw)
	if code == "" {
		return ""
	}
	if msg, ok := preAuthErrorMessages[code]; ok {
		return msg
	}
	return "Authentication failed. Please try signing in again."
}
