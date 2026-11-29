<script>
import { basePath } from "../lib/api.js";
import {
  app,
  NAV_ITEMS,
  navigate,
  signOut,
  toggleTheme,
} from "../lib/state.svelte.js";
import { closeTopLayer, isOutsideElementRect } from "../lib/topLayer.js";
import Button from "./Button.svelte";
import Icon from "./Icon.svelte";

let mobileDialog = $state(null);
let pressedOutsideMobile = false;

const mountPrefix = $derived(basePath());
const GROUPS = [
  { id: "monitor", label: "Core" },
  { id: "automate", label: "Side Effects" },
  { id: "observe", label: "Telemetry" },
  { id: "system", label: "Instance" },
];

// Sync mobile navigation <dialog> via showModal() so AT gets native modal semantics,
// background inertness, Esc dismissal, and focus restoration.
$effect(() => {
  if (!mobileDialog) return;
  if (app.mobileMenuOpen) {
    mobileDialog.removeAttribute("data-closing");
    pressedOutsideMobile = false;
    if (!mobileDialog.open) {
      mobileDialog.showModal();
    }
  } else if (mobileDialog.open) {
    closeTopLayer(mobileDialog);
  }
});

// Close the mobile modal <dialog> whenever the viewport reaches >= 48rem (`md:`),
// because `md:hidden` hides the element visually without removing top-layer modal inertness.
$effect(() => {
  if (typeof window === "undefined") return;
  const mql = window.matchMedia("(min-width: 48rem)");
  const handleViewportChange = (e) => {
    if (e.matches) {
      app.mobileMenuOpen = false;
    }
  };
  if (mql.matches) {
    app.mobileMenuOpen = false;
  }
  mql.addEventListener("change", handleViewportChange);
  return () => mql.removeEventListener("change", handleViewportChange);
});

function handleMobilePointerDown(e) {
  if (!mobileDialog) return;
  pressedOutsideMobile =
    e.target === mobileDialog && isOutsideElementRect(e, mobileDialog);
}

function handleMobilePointerUp(e) {
  if (!mobileDialog) return;
  if (
    pressedOutsideMobile &&
    e.target === mobileDialog &&
    isOutsideElementRect(e, mobileDialog)
  ) {
    closeTopLayer(mobileDialog);
  }
  pressedOutsideMobile = false;
}

function handleMobileCancel(e) {
  if (e.cancelable) {
    e.preventDefault();
    closeTopLayer(mobileDialog);
  }
}

function selectNav(e, viewId) {
  e.preventDefault();
  navigate(viewId);
}
</script>

{#snippet sidebarBody(isMobile = false)}
  <div class="flex h-full flex-col gap-4 p-2 text-sidebar-foreground">
    <div class="flex h-9 items-center justify-between gap-2 px-2">
      <a
        href="#/overview"
        onclick={(e) => selectNav(e, "overview")}
        class="flex min-w-0 items-center gap-2 rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <span
          class="grid size-6 shrink-0 place-items-center rounded-[7px] bg-primary text-primary-foreground shadow-xs"
          aria-hidden="true"
        >
          <svg class="size-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3">
            <circle cx="12" cy="12" r="7.5" />
            <circle cx="12" cy="12" r="2.2" fill="currentColor" stroke="none" />
          </svg>
        </span>
        <span class="truncate text-[15px] font-semibold tracking-tight">who</span>
        {#if mountPrefix !== "/"}
          <span
            class="rounded bg-sidebar-accent px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground"
          >
            {mountPrefix}
          </span>
        {/if}
      </a>

      {#if isMobile}
        <Button
          variant="ghost"
          size="sm"
          icon
          aria-label="Close navigation menu"
          onclick={() => (app.mobileMenuOpen = false)}
        >
          <Icon name="x" size={16} />
        </Button>
      {:else}
        <Button
          variant="ghost"
          size="sm"
          icon
          aria-label="Collapse sidebar"
          aria-keyshortcuts="Control+B Meta+B"
          onclick={() => (app.sidebarOpen = false)}
        >
          <Icon name="layout-sidebar" size={15} />
        </Button>
      {/if}
    </div>

    <nav class="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto px-0.5" aria-label="Dashboard sections">
      {#each GROUPS as group (group.id)}
        {@const items = NAV_ITEMS.filter((i) => i.group === group.id)}
        <div class="flex flex-col gap-0.5">
          <div class="px-2 pb-1 text-[11px] font-medium tracking-wide text-faint-foreground uppercase">
            {group.label}
          </div>
          <ul class="flex flex-col gap-0.5">
            {#each items as item (item.id)}
              {@const active = app.route.view === item.id}
              <li>
                <a
                  href="#/{item.id}"
                  aria-current={active ? "page" : undefined}
                  onclick={(e) => selectNav(e, item.id)}
                  class="group flex h-8.5 items-center gap-2.5 rounded-md px-2 text-[13.5px] outline-none focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:ring-inset {active
                    ? 'bg-nav-active font-medium text-foreground'
                    : 'text-muted-foreground hover:bg-nav-hover hover:text-foreground'}"
                >
                  <Icon
                    name={item.icon}
                    size={16}
                    class={active ? "text-foreground" : "text-faint-foreground group-hover:text-foreground"}
                  />
                  <span class="min-w-0 flex-1 truncate">{item.label}</span>
                  <kbd
                    class="sb-hint"
                    class:on={app.chord === "g"}
                    aria-hidden="true"
                  >
                    {item.chord.toUpperCase()}
                  </kbd>
                </a>
              </li>
            {/each}
          </ul>
        </div>
      {/each}
    </nav>

    <div class="mt-auto flex flex-col gap-2 border-t border-sidebar-border pt-2.5">
      <div class="flex items-center justify-between gap-1.5 px-1.5">
        <div class="min-w-0 flex-1">
          <div class="truncate text-xs font-medium text-foreground">
            {app.user?.name || app.user?.email || "Administrator"}
          </div>
          {#if app.user?.email && app.user?.name}
            <div class="truncate text-[11px] text-muted-foreground">
              {app.user.email}
            </div>
          {:else if app.user?.sub}
            <div class="truncate font-mono text-[10.5px] text-faint-foreground">
              {app.user.sub}
            </div>
          {/if}
        </div>

        <div class="flex shrink-0 items-center gap-0.5">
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
              <Icon name="sun" size={15} />
              <span class="sr-only">Switch to light theme</span>
            {:else}
              <Icon name="moon" size={15} />
              <span class="sr-only">Switch to dark theme</span>
            {/if}
            {#if app.theme !== "system"}
              <span
                class="absolute top-1 right-1 size-1.5 rounded-full bg-info"
                aria-hidden="true"
              ></span>
            {/if}
          </Button>

          <Button
            variant="ghost"
            size="sm"
            icon
            title="Sign out"
            aria-label="Sign out"
            onclick={signOut}
          >
            <Icon name="logout" size={15} />
          </Button>
        </div>
      </div>
    </div>
  </div>
{/snippet}

<!-- Desktop inset sidebar -->
<div
  class="hidden shrink-0 md:block {app.sidebarOpen ? 'w-[15rem]' : 'w-0'} overflow-hidden motion-safe:transition-[width] motion-safe:duration-200 motion-safe:ease-out"
  inert={!app.sidebarOpen || undefined}
>
  <aside aria-label="Main navigation" class="h-dvh w-[15rem] bg-sidebar">
    {@render sidebarBody(false)}
  </aside>
</div>

<!-- Mobile modal navigation drawer -->
<dialog
  bind:this={mobileDialog}
  aria-label="Main navigation"
  onpointerdown={handleMobilePointerDown}
  onpointerup={handleMobilePointerUp}
  onpointercancel={() => {
    pressedOutsideMobile = false;
  }}
  oncancel={handleMobileCancel}
  onclose={() => {
    if (mobileDialog) {
      mobileDialog.returnValue = "";
      mobileDialog.removeAttribute("data-closing");
    }
    pressedOutsideMobile = false;
    app.mobileMenuOpen = false;
  }}
  class="mobile-nav-dialog border-0 border-r border-sidebar-border bg-sidebar p-0 text-sidebar-foreground shadow-overlay md:hidden"
>
  {@render sidebarBody(true)}
</dialog>

<style>
  .sb-hint {
    display: grid;
    place-items: center;
    min-width: 19px;
    height: 19px;
    padding-inline: 4px;
    border-radius: 5px;
    border: 1px solid var(--border);
    background: var(--background);
    font: 500 10.5px/1 var(--font-sans);
    color: var(--muted-foreground);
    opacity: 0;
    scale: 0.9;
    pointer-events: none;
    @media (prefers-reduced-motion: no-preference) {
      transition:
        opacity 130ms ease-out,
        scale 130ms cubic-bezier(0.23, 1, 0.32, 1);
    }
  }

  .sb-hint.on {
    opacity: 1;
    scale: 1;
  }
</style>
