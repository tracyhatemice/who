<script>
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Icon from "../components/Icon.svelte";
import Tag from "../components/Tag.svelte";
import { basePath, loginHref } from "../lib/api.js";
import { app, refreshAuth, toggleTheme } from "../lib/state.svelte.js";

let checking = $state(false);
let redirecting = $state(false);

const callbackUrl = $derived.by(() => {
  if (typeof location === "undefined") return "https://who.example.com/auth/oidc/callback";
  const prefix = basePath();
  const cleanPrefix = prefix === "/" ? "" : prefix;
  return `${location.origin}${cleanPrefix}/auth/oidc/callback`;
});

const envSnippet = $derived(
  `WHO_OIDC_ISSUER=https://idp.example.com\nWHO_OIDC_CLIENT_ID=who-admin\nWHO_OIDC_CLIENT_SECRET=your-client-secret\nWHO_OIDC_ALLOWED_EMAILS=admin@example.com`,
);

async function recheck() {
  checking = true;
  try {
    await refreshAuth();
  } finally {
    checking = false;
  }
}

function startLogin() {
  redirecting = true;
}
</script>

<main
  class="login-layout relative isolate grid min-h-dvh justify-items-center bg-sidebar px-4 py-10 text-foreground"
>
  <div class="fixed top-3.5 right-3.5 z-10">
    <Button
      variant="ghost"
      size="sm"
      icon
      title={app.resolvedTheme === "dark"
        ? "Switch to light theme"
        : "Switch to dark theme"}
      onclick={toggleTheme}
    >
      {#if app.resolvedTheme === "dark"}
        <Icon name="sun" size={16} />
        <span class="sr-only">Switch to light theme</span>
      {:else}
        <Icon name="moon" size={16} />
        <span class="sr-only">Switch to dark theme</span>
      {/if}
    </Button>
  </div>

  <div
    class="row-start-2 w-full {app.oidcEnabled ? 'max-w-[24rem]' : 'max-w-[30rem]'}"
  >
    <div class="overflow-hidden rounded-xl border border-border bg-background shadow-panel">
      <!-- Cap-inspired notched card header -->
      <div class="notch-shadow flex h-11 items-stretch">
        <div
          class="relative flex items-center gap-2 rounded-tl-[11px] bg-sidebar ps-4 pe-2"
        >
          <span
            class="grid size-[22px] place-items-center rounded-[6px] bg-primary text-primary-foreground"
            aria-hidden="true"
          >
            <svg class="size-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3">
              <circle cx="12" cy="12" r="7.5" />
              <circle cx="12" cy="12" r="2.2" fill="currentColor" stroke="none" />
            </svg>
          </span>
          <span class="text-[15px] font-semibold tracking-tight">who</span>
          <span class="absolute inset-x-0 bottom-0 h-px bg-border"></span>
        </div>

        <svg class="h-11 w-7 shrink-0" viewBox="0 0 28 44" aria-hidden="true">
          <path
            fill="var(--sidebar)"
            d="M0 0H28C21.5 0 18.6 3 17.6 8.4L14 35.6C13 41 10 44 4 44H0Z"
          />
          <path
            fill="none"
            stroke="var(--border)"
            d="M28 -1C21.8-1 19.1 3 18.1 8.5L14.5 35.5C13.5 40.8 10.3 43.5 4 43.5H0"
          />
        </svg>

        <div class="flex flex-1 items-center justify-end pe-3.5">
          {#if !app.oidcEnabled}
            <Tag tone="warning" dot>Locked</Tag>
          {:else}
            <Tag tone="brand">OIDC PKCE</Tag>
          {/if}
        </div>
      </div>

      {#if !app.oidcEnabled}
        <div class="flex flex-col gap-4 px-5 pt-5 pb-5">
          <div class="flex items-start gap-3">
            <span
              class="grid size-10 shrink-0 place-items-center rounded-[10px] bg-sidebar text-muted-foreground ring-1 ring-border"
            >
              <Icon name="lock" size={18} />
            </span>
            <div class="min-w-0 flex-1">
              <h1 class="text-base font-semibold text-balance">
                Admin dashboard is locked
              </h1>
              <p class="mt-1 text-sm leading-relaxed text-pretty text-muted-foreground">
                Configure an OpenID Connect provider to enable admin sign-in and unlock
                <code class="rounded bg-muted px-1 py-0.5 font-mono text-xs">/api/v1/*</code>.
                Public reflection endpoints continue serving traffic normally.
              </p>
            </div>
          </div>

          {#if app.authError}
            <div
              role="alert"
              class="flex items-start gap-2.5 rounded-lg border border-destructive/30 bg-[var(--badge-red-bg)] px-3 py-2.5 text-xs text-[var(--badge-red-fg)]"
            >
              <Icon name="alert" size={15} class="mt-0.5 shrink-0" />
              <span class="flex-1 text-pretty">{app.authError}</span>
            </div>
          {/if}

          <div class="flex flex-col gap-2 rounded-lg border border-border bg-sidebar/60 p-3.5">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-medium text-foreground">
                Required environment variables
              </span>
              <span class="font-mono text-[11px] text-faint-foreground">
                --oidc-*
              </span>
            </div>

            <pre
              class="overflow-x-auto rounded-md border border-border bg-background p-2.5 font-mono text-[11.5px] leading-relaxed text-foreground">{envSnippet}</pre>

            <div class="pt-1">
              <div class="pb-1 text-[11.5px] font-medium text-muted-foreground">
                Redirect URI to register with your IdP
              </div>
              <CopyText value={callbackUrl} label="Copy callback URL" />
            </div>

            <dl class="mt-1 grid grid-cols-1 gap-1.5 text-xs text-muted-foreground">
              <div class="flex items-baseline justify-between gap-2">
                <dt class="font-mono text-[11px] text-foreground">WHO_OIDC_ISSUER</dt>
                <dd class="text-right text-[11.5px]">Provider discovery URL (required)</dd>
              </div>
              <div class="flex items-baseline justify-between gap-2">
                <dt class="font-mono text-[11px] text-foreground">WHO_OIDC_CLIENT_ID</dt>
                <dd class="text-right text-[11.5px]">OAuth2 / OIDC client ID (required)</dd>
              </div>
              <div class="flex items-baseline justify-between gap-2">
                <dt class="font-mono text-[11px] text-foreground">WHO_OIDC_ALLOWED_EMAILS</dt>
                <dd class="text-right text-[11.5px]">Verified email allowlist (recommended)</dd>
              </div>
              <div class="flex items-baseline justify-between gap-2">
                <dt class="font-mono text-[11px] text-foreground">WHO_OIDC_ALLOWED_SUBS</dt>
                <dd class="text-right text-[11.5px]">Subject claim allowlist (optional)</dd>
              </div>
            </dl>
          </div>

          <Button
            variant="secondary"
            size="lg"
            class="w-full"
            leadingIcon="refresh"
            iconSize={15}
            spinLeading
            loading={checking}
            onclick={recheck}
          >
            Re-check OIDC status
          </Button>
        </div>
      {:else}
        <div class="flex flex-col gap-4 px-5 pt-5 pb-5">
          <div class="flex flex-col gap-1">
            <h1 class="text-base font-semibold text-balance">Sign in</h1>
            <p class="text-sm leading-relaxed text-pretty text-muted-foreground">
              Authenticate with your configured OpenID Connect provider to manage records, DDNS rules, webhooks, and logs.
            </p>
          </div>

          {#if app.authError}
            <div
              role="alert"
              class="flex items-start gap-2.5 rounded-lg border border-destructive/30 bg-[var(--badge-red-bg)] px-3 py-2.5 text-xs text-[var(--badge-red-fg)]"
            >
              <Icon name="alert" size={15} class="mt-0.5 shrink-0" />
              <span class="min-w-0 flex-1 text-pretty">{app.authError}</span>
              <button
                type="button"
                aria-label="Dismiss error"
                onclick={() => (app.authError = "")}
                class="rounded p-0.5 opacity-75 hover:opacity-100"
              >
                <Icon name="x" size={13} />
              </button>
            </div>
          {/if}

          <Button
            variant="primary"
            size="lg"
            href={loginHref()}
            leadingIcon="shield"
            iconSize={16}
            loading={redirecting}
            onclick={startLogin}
            class="w-full"
          >
            {redirecting ? "Redirecting to provider…" : "Sign in with OIDC"}
          </Button>
        </div>
      {/if}
    </div>

    <div class="mt-3.5 flex items-center justify-between px-1 text-xs text-muted-foreground">
      <span>Self-hosted IP reflection &amp; DDNS</span>
      <span class="font-mono text-[11px] text-faint-foreground">/whoami · /iam · /whois</span>
    </div>
  </div>
</main>

<style>
  .login-layout {
    grid-template-rows: max(0px, calc((100dvh - 24rem) * 0.38)) auto 1fr;
  }
</style>
