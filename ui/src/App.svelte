<script>
import { onMount, untrack } from "svelte";
import Button from "./components/Button.svelte";
import CopyText from "./components/CopyText.svelte";
import Dialog from "./components/Dialog.svelte";
import Icon from "./components/Icon.svelte";
import NotchFilter from "./components/NotchFilter.svelte";
import Sidebar from "./components/Sidebar.svelte";
import Toasts from "./components/Toasts.svelte";
import { listRecords } from "./lib/api.js";
import {
  app,
  CHORD_MAP,
  closeRecordDrawer,
  initApp,
  navigate,
} from "./lib/state.svelte.js";
import AccessLog from "./views/AccessLog.svelte";
import AuditLog from "./views/AuditLog.svelte";
import DDNS from "./views/DDNS.svelte";
import DeliveryLog from "./views/DeliveryLog.svelte";
import IPHistory from "./views/IPHistory.svelte";
import Login from "./views/Login.svelte";
import Overview from "./views/Overview.svelte";
import RecordDrawer from "./views/RecordDrawer.svelte";
import RecordModal from "./views/RecordModal.svelte";
import Records from "./views/Records.svelte";
import Settings from "./views/Settings.svelte";
import Touch from "./views/Touch.svelte";
import Webhooks from "./views/Webhooks.svelte";

onMount(() => {
  initApp();
});

// Shared modal state so Create/Edit and One-Time Token Reveal work seamlessly
// whether invoked from Overview, Records, or RecordDrawer.
let modalOpen = $state(false);
let modalMode = $state("create");
let modalRecord = $state(null);
let modalExisting = $state([]);

let tokenReveal = $state(null);
let chordTimer = null;

async function openRecordModal(mode = "create", rec = null, existing = null) {
  modalMode = mode;
  modalRecord = rec;
  if (Array.isArray(existing) && existing.length > 0) {
    modalExisting = existing;
  } else {
    try {
      const res = await listRecords();
      modalExisting = res?.items ?? [];
    } catch {
      modalExisting = [];
    }
  }
  modalOpen = true;
}

$effect(() => {
  if (app.createRecordOpen) {
    app.createRecordOpen = false;
    untrack(() => openRecordModal("create", null, null));
  }
});

function focusSearchInput() {
  const existing = document.querySelector("[data-search-input]");
  if (existing) {
    existing.focus();
    existing.select?.();
    return;
  }
  navigate("records");
  let tries = 0;
  const attempt = () => {
    const el = document.querySelector("[data-search-input]");
    if (el) {
      el.focus();
      return;
    }
    if (++tries < 30) requestAnimationFrame(attempt);
  };
  requestAnimationFrame(attempt);
}

function handleWindowKeydown(e) {
  if (!app.ready || !app.authenticated) return;

  const key = e.key.toLowerCase();

  // Ctrl+B / Cmd+B toggles desktop sidebar
  if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && key === "b") {
    e.preventDefault();
    app.sidebarOpen = !app.sidebarOpen;
    return;
  }

  // Ignore single-key / chord shortcuts inside inputs or open modal dialogs/drawers
  if (
    e.defaultPrevented ||
    e.metaKey ||
    e.ctrlKey ||
    e.altKey ||
    e.isComposing ||
    e.target?.closest?.(
      "input, textarea, select, [contenteditable]:not([contenteditable='false'])",
    ) ||
    document.querySelector("dialog[open]")
  ) {
    if (app.chord) {
      app.chord = null;
      clearTimeout(chordTimer);
    }
    return;
  }

  if (app.chord === "g") {
    app.chord = null;
    clearTimeout(chordTimer);
    if (CHORD_MAP[key]) {
      e.preventDefault();
      navigate(CHORD_MAP[key]);
    }
    return;
  }

  if (e.key === "/") {
    e.preventDefault();
    focusSearchInput();
  } else if (key === "g" && !e.shiftKey) {
    app.chord = "g";
    clearTimeout(chordTimer);
    chordTimer = setTimeout(() => {
      app.chord = null;
    }, 1200);
  }
}

const tokenCurlSnippet = $derived.by(() => {
  if (!tokenReveal) return "";
  const origin =
    typeof location !== "undefined" ? location.origin : "http://localhost:8080";
  return `curl -fsSL -H "Authorization: Bearer ${tokenReveal.token}" "${origin}/iam/${encodeURIComponent(tokenReveal.iam)}"`;
});
</script>

<svelte:window
  onkeydown={handleWindowKeydown}
  onblur={() => {
    app.chord = null;
    clearTimeout(chordTimer);
  }}
/>

<a
  href="#main"
  class="fixed start-3 top-3 z-[200] -translate-y-24 rounded-lg bg-popover px-3 py-2 text-sm font-medium text-popover-foreground shadow-overlay focus-visible:translate-y-0 motion-safe:transition-transform motion-safe:duration-200"
>
  Skip to content
</a>

<NotchFilter />

{#if !app.ready}
  <div class="grid min-h-dvh place-items-center bg-sidebar text-muted-foreground" role="status">
    <div class="flex items-center gap-2 text-sm">
      <Icon name="loader" size={18} />
      <span>Loading dashboard…</span>
    </div>
  </div>
{:else if !app.authenticated}
  <Login />
{:else}
  <div class="flex h-dvh min-h-0 w-full overflow-hidden bg-sidebar text-foreground">
    <Sidebar />

    <div
      class="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background md:m-2 {app.sidebarOpen
        ? 'md:ms-0'
        : 'md:ms-2'} md:rounded-lg"
    >
      <main
        id="main"
        tabindex="-1"
        class="flex min-h-0 flex-1 flex-col overflow-y-auto outline-none"
      >
        {#if app.route.view === "overview"}
          <Overview />
        {:else if app.route.view === "records"}
          <Records
            onopenmodal={openRecordModal}
            ontokenrevealed={(info) => (tokenReveal = info)}
          />
        {:else if app.route.view === "ddns"}
          <DDNS />
        {:else if app.route.view === "webhooks"}
          <Webhooks />
        {:else if app.route.view === "touch"}
          <Touch />
        {:else if app.route.view === "access"}
          <AccessLog />
        {:else if app.route.view === "history"}
          <IPHistory />
        {:else if app.route.view === "deliveries"}
          <DeliveryLog />
        {:else if app.route.view === "audit"}
          <AuditLog />
        {:else if app.route.view === "settings"}
          <Settings />
        {:else}
          <Overview />
        {/if}
      </main>

      <!-- Cap inset frame hairline -->
      <div
        class="pointer-events-none absolute inset-0 z-40 hidden rounded-[inherit] shadow-[inset_0_0_0_1px_var(--border)] md:block"
        aria-hidden="true"
      ></div>
    </div>
  </div>

  <RecordDrawer
    iam={app.drawerIam}
    onclose={closeRecordDrawer}
    onedit={(rec) => openRecordModal("edit", rec, null)}
    ontokenrevealed={(info) => (tokenReveal = info)}
  />

  <RecordModal
    bind:open={modalOpen}
    mode={modalMode}
    record={modalRecord}
    existingRecords={modalExisting}
  />

  {#if tokenReveal}
    <Dialog
      open={true}
      size="md"
      guard={true}
      title="Bearer Token Generated"
      description="Copy this token now. Only its SHA-256 hash is stored in SQLite, so the plaintext value cannot be shown again."
      onclose={() => (tokenReveal = null)}
    >
      <div class="flex flex-col gap-3.5">
        <div class="flex flex-col gap-1.5">
          <span class="text-xs font-medium text-foreground">
            Token for <code class="font-mono">{tokenReveal.iam}</code>
          </span>
          <CopyText value={tokenReveal.token} label="Copy bearer token" />
        </div>

        <div class="flex flex-col gap-1.5">
          <span class="text-xs font-medium text-muted-foreground">
            Example <code class="font-mono">curl</code> command
          </span>
          <CopyText value={tokenCurlSnippet} label="Copy curl command" />
        </div>
      </div>

      {#snippet footer()}
        <Button variant="primary" onclick={() => (tokenReveal = null)}>
          I've saved this token
        </Button>
      {/snippet}
    </Dialog>
  {/if}
{/if}

<Toasts />
