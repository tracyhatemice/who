<script>
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Empty from "../components/Empty.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Switch from "../components/Switch.svelte";
import Tag from "../components/Tag.svelte";
import {
  deleteDDNS,
  deleteWebhook,
  listDDNS,
  listRecords,
  listSecrets,
  listWebhooks,
  testDDNS,
  testWebhook,
  updateDDNS,
  updateWebhook,
} from "../lib/api.js";
import {
  deliveryStatusLabel,
  formatDateTime,
  formatDurationMs,
  formatNumber,
  formatRelative,
} from "../lib/format.js";
import { DEFAULT_PROVIDER_ID, providerLabel } from "../lib/providers.js";
import {
  app,
  bumpDataVersion,
  openRecordDrawer,
} from "../lib/state.svelte.js";
import { confirmDialog, toast } from "../lib/toast.svelte.js";
import DDNSModal from "./DDNSModal.svelte";
import WebhookModal from "./WebhookModal.svelte";

let activeTab = $state(app.route.sub === "webhooks" ? "webhooks" : "ddns");
let ddnsItems = $state([]);
let webhookItems = $state([]);
let existingRecords = $state([]);
let secrets = $state([]);
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");
let query = $state("");

let busyDdnsId = $state(null);
let testingDdnsId = $state(null);
let busyWebhookId = $state(null);
let testingWebhookId = $state(null);

let ddnsModalOpen = $state(false);
let ddnsModalMode = $state("create");
let ddnsModalRule = $state(null);

let webhookModalOpen = $state(false);
let webhookModalMode = $state("create");
let webhookModalItem = $state(null);

let tablistEl = $state(null);
let reqSeq = 0;

$effect(() => {
  if (app.route.sub === "webhooks") activeTab = "webhooks";
  else if (app.route.sub === "ddns") activeTab = "ddns";
});

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else if (!ddnsItems.length && !webhookItems.length) loading = true;

  try {
    const [ddnsRes, whRes, recRes, secRes] = await Promise.all([
      listDDNS(),
      listWebhooks(),
      listRecords(),
      listSecrets(),
    ]);
    if (seq !== reqSeq) return;
    ddnsItems = ddnsRes?.items ?? [];
    webhookItems = whRes?.items ?? [];
    existingRecords = recRes?.items ?? [];
    secrets = secRes?.items ?? [];
    loadError = "";
  } catch (err) {
    if (seq !== reqSeq) return;
    loadError = err?.message || "Failed to load integrations.";
    if (isManual) toast.error("Failed to refresh integrations", loadError);
  } finally {
    if (seq === reqSeq) {
      loading = false;
      refreshing = false;
    }
  }
}

$effect(() => {
  app.dataVersion;
  load(false);
});

function selectTab(next, focusBtn = false) {
  activeTab = next;
  if (typeof history !== "undefined") {
    history.replaceState(null, "", `#/integrations/${next}`);
  }
  if (focusBtn && tablistEl) {
    const btn = tablistEl.querySelector(`[data-tab="${next}"]`);
    btn?.focus();
    btn?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }
}

function handleTabKeydown(e) {
  const order = ["ddns", "webhooks"];
  const idx = order.indexOf(activeTab);
  if (e.key === "ArrowRight") {
    e.preventDefault();
    selectTab(order[(idx + 1) % order.length], true);
  } else if (e.key === "ArrowLeft") {
    e.preventDefault();
    selectTab(order[(idx - 1 + order.length) % order.length], true);
  } else if (e.key === "Home") {
    e.preventDefault();
    selectTab(order[0], true);
  } else if (e.key === "End") {
    e.preventDefault();
    selectTab(order[order.length - 1], true);
  }
}

const filteredDDNS = $derived.by(() => {
  const q = query.trim().toLowerCase();
  if (!q) return ddnsItems;
  return ddnsItems.filter(
    (r) =>
      r.iam.toLowerCase().includes(q) ||
      r.domain.toLowerCase().includes(q) ||
      (r.zoneId ?? "").toLowerCase().includes(q) ||
      (r.provider || "").toLowerCase().includes(q) ||
      providerLabel(r.provider).toLowerCase().includes(q) ||
      (r.secretName || "").toLowerCase().includes(q) ||
      (r.ipVersion || "auto").toLowerCase().includes(q),
  );
});

const filteredWebhooks = $derived.by(() => {
  const q = query.trim().toLowerCase();
  if (!q) return webhookItems;
  return webhookItems.filter(
    (w) =>
      w.iam.toLowerCase().includes(q) ||
      w.url.toLowerCase().includes(q) ||
      w.method.toLowerCase().includes(q) ||
      Object.keys(w.headers ?? {}).some((k) => k.toLowerCase().includes(q)),
  );
});

function ipVersionBadge(ipVersion) {
  if (ipVersion === "ipv4") return { label: "IPv4 · A", tone: "success" };
  if (ipVersion === "ipv6") return { label: "IPv6 · AAAA", tone: "brand" };
  return { label: "Auto · A/AAAA", tone: "outline" };
}

function openCreateActive() {
  if (activeTab === "webhooks") {
    webhookModalMode = "create";
    webhookModalItem = null;
    webhookModalOpen = true;
  } else {
    ddnsModalMode = "create";
    ddnsModalRule = null;
    ddnsModalOpen = true;
  }
}

async function handleToggleDDNS(rule, nextEnabled) {
  busyDdnsId = rule.id;
  try {
    await updateDDNS(rule.id, {
      iam: rule.iam,
      provider: rule.provider || DEFAULT_PROVIDER_ID,
      secretId: rule.secretId,
      domain: rule.domain,
      ipVersion: rule.ipVersion,
      zoneId: rule.zoneId,
      ttl: rule.ttl,
      enabled: nextEnabled,
    });
    toast.success(
      `${nextEnabled ? "Enabled" : "Paused"} ${rule.domain}`,
    );
    bumpDataVersion();
  } catch (err) {
    toast.error(`Couldn't update ${rule.domain}`, err?.message);
    load(false);
  } finally {
    busyDdnsId = null;
  }
}

async function handleTestDDNS(rule) {
  testingDdnsId = rule.id;
  const provName = providerLabel(rule.provider);
  try {
    const res = await testDDNS(rule.id);
    if (res.status === "ok") {
      toast.success(
        `${provName} update succeeded (${formatDurationMs(res.durationMs)})`,
        `${rule.domain} → ${res.ip || "current IP"}`,
      );
    } else {
      toast.error(
        `${provName} test failed for ${rule.domain}`,
        res.error || `HTTP ${res.httpStatus}`,
      );
    }
    bumpDataVersion();
  } catch (err) {
    toast.error(`Cannot test ${rule.domain}`, err?.message);
  } finally {
    testingDdnsId = null;
  }
}

async function handleDeleteDDNS(rule) {
  const provName = providerLabel(rule.provider);
  const zoneDetail = rule.zoneId
    ? ` (${provName} zone ${rule.zoneId})`
    : ` (${provName})`;
  const ok = await confirmDialog({
    title: `Delete DDNS rule for ${rule.domain}?`,
    description: `Changes to ${rule.iam} will stop updating ${rule.domain}${zoneDetail}. Existing DNS records at your provider are not deleted.`,
    confirmText: "Delete Rule",
    danger: true,
  });
  if (!ok) return;

  busyDdnsId = rule.id;
  try {
    await deleteDDNS(rule.id);
    toast.success(`Deleted ${rule.domain}`);
    bumpDataVersion();
  } catch (err) {
    toast.error(`Failed to delete ${rule.domain}`, err?.message);
  } finally {
    busyDdnsId = null;
  }
}

async function handleToggleWebhook(hook, nextEnabled) {
  busyWebhookId = hook.id;
  try {
    await updateWebhook(hook.id, {
      iam: hook.iam,
      url: hook.url,
      method: hook.method,
      enabled: nextEnabled,
    });
    toast.success(
      `${nextEnabled ? "Enabled" : "Paused"} webhook`,
      hook.url,
    );
    bumpDataVersion();
  } catch (err) {
    toast.error("Couldn't update webhook", err?.message);
    load(false);
  } finally {
    busyWebhookId = null;
  }
}

async function handleTestWebhook(hook) {
  testingWebhookId = hook.id;
  try {
    const res = await testWebhook(hook.id);
    if (res.status === "ok") {
      toast.success(
        `Webhook delivered (${res.httpStatus || 200} · ${formatDurationMs(res.durationMs)})`,
        `${hook.method} ${hook.url} (${res.ip || "current IP"})`,
      );
    } else {
      toast.error(
        `Webhook test failed (${res.httpStatus || "network"})`,
        res.error || hook.url,
      );
    }
    bumpDataVersion();
  } catch (err) {
    toast.error("Cannot test webhook", err?.message);
  } finally {
    testingWebhookId = null;
  }
}

async function handleDeleteWebhook(hook) {
  const ok = await confirmDialog({
    title: "Delete webhook?",
    description: `Outbound ${hook.method} notifications to ${hook.url} for ${hook.iam} will be permanently removed.`,
    confirmText: "Delete Webhook",
    danger: true,
  });
  if (!ok) return;

  busyWebhookId = hook.id;
  try {
    await deleteWebhook(hook.id);
    toast.success("Deleted webhook", hook.url);
    bumpDataVersion();
  } catch (err) {
    toast.error("Failed to delete webhook", err?.message);
  } finally {
    busyWebhookId = null;
  }
}
</script>

<PageHeader
  title="DDNS & Webhooks"
  description="Dynamic DNS rules and outbound HTTP webhooks triggered on IP changes."
>
  {#snippet actions()}
    <Button
      variant="ghost"
      size="sm"
      loading={refreshing}
      onclick={() => load(true)}
    >
      <Icon name="refresh" size={14} />
      <span class="hidden sm:inline">Refresh</span>
    </Button>
    <Button variant="primary" size="sm" onclick={openCreateActive}>
      <Icon name="plus" size={14} />
      {activeTab === "webhooks" ? "New Webhook" : "New DDNS Rule"}
    </Button>
  {/snippet}

  <div class="flex w-full flex-wrap items-center justify-between gap-3">
    <!-- Accessible WAI-ARIA tablist (selection follows focus + border underline for forced-colors) -->
    <div
      bind:this={tablistEl}
      role="tablist"
      aria-label="Integration types"
      class="who-tablist flex max-w-full items-center gap-1 overflow-x-auto border-b border-border"
    >
      <button
        id="tab-ddns"
        data-tab="ddns"
        type="button"
        role="tab"
        aria-selected={activeTab === "ddns"}
        aria-controls="panel-ddns"
        tabindex={activeTab === "ddns" ? 0 : -1}
        onclick={() => selectTab("ddns")}
        onkeydown={handleTabKeydown}
        class="who-tab relative inline-flex h-9 shrink-0 items-center gap-2 px-3 text-xs font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <Icon name="globe" size={14} />
        <span>DDNS</span>
        <span class="rounded-full bg-sidebar px-1.5 py-0.5 text-[11px] tabular-nums text-muted-foreground ring-1 ring-inset ring-border">
          {formatNumber(ddnsItems.length)}
        </span>
      </button>

      <button
        id="tab-webhooks"
        data-tab="webhooks"
        type="button"
        role="tab"
        aria-selected={activeTab === "webhooks"}
        aria-controls="panel-webhooks"
        tabindex={activeTab === "webhooks" ? 0 : -1}
        onclick={() => selectTab("webhooks")}
        onkeydown={handleTabKeydown}
        class="who-tab relative inline-flex h-9 shrink-0 items-center gap-2 px-3 text-xs font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <Icon name="webhook" size={14} />
        <span>Webhooks</span>
        <span class="rounded-full bg-sidebar px-1.5 py-0.5 text-[11px] tabular-nums text-muted-foreground ring-1 ring-inset ring-border">
          {formatNumber(webhookItems.length)}
        </span>
      </button>
    </div>

    <!-- Search -->
    <search class="relative min-w-[15rem] flex-1 sm:max-w-xs">
      <label for="integrations-search" class="sr-only">
        Search DDNS rules and webhooks
      </label>
      <Icon
        name="search"
        size={14}
        class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-faint-foreground"
      />
      <input
        id="integrations-search"
        data-search-input
        type="search"
        autocomplete="off"
        autocorrect="off"
        autocapitalize="none"
        spellcheck="false"
        placeholder={activeTab === "webhooks"
          ? "Filter IAM, URL, or header…"
          : "Filter IAM, domain, provider, secret, or zone…"}
        bind:value={query}
        class="h-8.5 w-full rounded-lg border border-input bg-card pr-8 pl-8.5 text-sm text-foreground shadow-2xs outline-none placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
      />
      {#if query}
        <button
          type="button"
          aria-label="Clear search"
          onclick={() => (query = "")}
          class="absolute top-1/2 right-2 -translate-y-1/2 rounded p-0.5 text-faint-foreground hover:text-foreground"
        >
          <Icon name="x" size={13} />
        </button>
      {:else}
        <kbd
          aria-hidden="true"
          class="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2 rounded border border-border bg-sidebar px-1.5 py-0.5 font-sans text-[10.5px] font-medium text-faint-foreground"
        >
          /
        </kbd>
      {/if}
    </search>
  </div>
</PageHeader>

<!-- Tab Panels in normal block flow; padding/borders live on inner wrappers so hidden="until-found" collapses cleanly to 0px without intercepting pointer events -->
<div class="min-w-0">
  <!-- DDNS Panel -->
  <div
    id="panel-ddns"
    role="tabpanel"
    aria-labelledby="tab-ddns"
    hidden={activeTab !== "ddns" ? "until-found" : undefined}
    onbeforematch={() => selectTab("ddns")}
    class="min-w-0 {activeTab !== 'ddns' ? 'pointer-events-none' : ''}"
  >
    <div class="px-4 pt-4 pb-8 md:px-6">
      {#if loading && ddnsItems.length === 0}
        <div class="rounded-xl border border-border bg-card p-6 shadow-panel" aria-busy="true">
          <div class="flex flex-col gap-3">
            {#each [1, 2, 3] as idx (idx)}
              <div class="h-11 rounded-lg bg-muted"></div>
            {/each}
          </div>
        </div>
      {:else if loadError && ddnsItems.length === 0}
        <div class="rounded-xl border border-border bg-card shadow-panel">
          <Empty icon="alert" title="Couldn't load DDNS rules">
            {loadError}
            {#snippet action()}
              <Button onclick={() => load(true)}>Retry</Button>
            {/snippet}
          </Empty>
        </div>
      {:else if ddnsItems.length === 0}
        <div class="rounded-xl border border-border bg-card shadow-panel">
          <Empty icon="globe" title="No DDNS rules yet">
            Connect a DNS provider zone to automatically upsert <code class="font-mono text-xs">A</code> or <code class="font-mono text-xs">AAAA</code> records whenever an IAM host changes IP.
            {#snippet action()}
              <Button
                variant="primary"
                onclick={() => {
                  ddnsModalMode = "create";
                  ddnsModalRule = null;
                  ddnsModalOpen = true;
                }}
              >
                <Icon name="plus" size={14} />
                Create DDNS Rule
              </Button>
            {/snippet}
          </Empty>
        </div>
      {:else if filteredDDNS.length === 0}
        <div class="rounded-xl border border-border bg-card shadow-panel">
          <Empty icon="search" title="No matching DDNS rules">
            No DDNS rules matched "{query}".
            {#snippet action()}
              <Button onclick={() => (query = "")}>Clear filter</Button>
            {/snippet}
          </Empty>
        </div>
      {:else}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div
          tabindex="0"
          role="region"
          aria-label="DDNS rules"
          class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
        >
          <table class="who-resp-table w-full text-left text-sm">
            <caption class="sr-only">DDNS rules</caption>
            <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
              <tr>
                <th scope="col" class="px-4 py-2.5 font-medium">Domain</th>
                <th scope="col" class="px-3 py-2.5 font-medium">Provider &amp; Secret</th>
                <th scope="col" class="px-3 py-2.5 font-medium">IAM</th>
                <th scope="col" class="px-3 py-2.5 font-medium">Type &amp; TTL</th>
                <th scope="col" class="px-3 py-2.5 font-medium">Enabled</th>
                <th scope="col" class="px-3 py-2.5 font-medium">Last Delivery</th>
                <th scope="col" class="px-4 py-2.5 text-right font-medium">Actions</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border">
              {#each filteredDDNS as rule (rule.id)}
                {@const badge = ipVersionBadge(rule.ipVersion)}
                {@const busy = busyDdnsId === rule.id}
                {@const testing = testingDdnsId === rule.id}
                <tr class="transition-colors hover:bg-muted/35">
                  <th scope="row" class="px-4 py-3 font-normal">
                    <div class="flex flex-col items-start gap-0.5">
                      <CopyText inline value={rule.domain} label="Copy domain" class="-ms-1.5 font-semibold" />
                      {#if rule.zoneId}
                        <span class="font-mono text-[11px] text-faint-foreground">
                          Zone: {rule.zoneId}
                        </span>
                      {/if}
                    </div>
                  </th>

                  <td data-col="Provider & Secret" class="px-3 py-3 whitespace-nowrap">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <Tag tone="brand">{providerLabel(rule.provider)}</Tag>
                      <span class="inline-flex items-center gap-1 font-mono text-xs text-muted-foreground">
                        <Icon name="key" size={12} class="text-faint-foreground" />
                        <span>{rule.secretName || `#${rule.secretId}`}</span>
                      </span>
                    </div>
                  </td>

                  <td data-col="IAM" class="px-3 py-3 whitespace-nowrap">
                    <button
                      type="button"
                      onclick={() => openRecordDrawer(rule.iam)}
                      class="inline-flex items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-xs text-foreground transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60"
                    >
                      {rule.iam}
                    </button>
                  </td>

                  <td data-col="Type & TTL" class="px-3 py-3 whitespace-nowrap">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <Tag tone={badge.tone}>{badge.label}</Tag>
                      <span class="font-mono text-xs tabular-nums text-muted-foreground">
                        {rule.ttl}s
                      </span>
                    </div>
                  </td>

                  <td data-col="Enabled" class="px-3 py-3 whitespace-nowrap">
                    <Switch
                      checked={rule.enabled}
                      disabled={busy}
                      label="DDNS rule for {rule.domain}"
                      onchange={(next) => handleToggleDDNS(rule, next)}
                    />
                  </td>

                  <td data-col="Last Delivery" class="px-3 py-3">
                    {#if rule.lastDelivery}
                      <div class="flex flex-col items-start gap-1">
                        <div class="flex flex-wrap items-center gap-1.5">
                          <Tag
                            tone={rule.lastDelivery.status === "ok" ? "success" : "danger"}
                            dot
                            class="tabular-nums"
                          >
                            {deliveryStatusLabel(rule.lastDelivery)}
                          </Tag>
                          <span
                            class="text-xs tabular-nums text-muted-foreground"
                            title={formatDateTime(rule.lastDelivery.createdAt)}
                          >
                            {formatRelative(rule.lastDelivery.createdAt)}
                          </span>
                        </div>
                        {#if rule.lastDelivery.error}
                          <span class="max-w-xs truncate font-mono text-[11px] text-error" title={rule.lastDelivery.error}>
                            {rule.lastDelivery.error}
                          </span>
                        {/if}
                      </div>
                    {:else}
                      <span class="text-xs text-faint-foreground">Never</span>
                    {/if}
                  </td>

                  <td data-col="Actions" class="px-4 py-3 text-right whitespace-nowrap">
                    <div class="inline-flex flex-wrap items-center justify-end gap-1">
                      <Button
                        variant="secondary"
                        size="xs"
                        loading={testing}
                        disabled={busy}
                        aria-label="Sync / Test {rule.domain}"
                        onclick={() => handleTestDDNS(rule)}
                      >
                        <Icon name="bolt" size={12.5} />
                        Sync / Test
                      </Button>

                      <Button
                        variant="ghost"
                        size="xs"
                        disabled={busy || testing}
                        aria-label="Edit {rule.domain}"
                        onclick={() => {
                          ddnsModalMode = "edit";
                          ddnsModalRule = rule;
                          ddnsModalOpen = true;
                        }}
                      >
                        <Icon name="edit" size={12.5} />
                        Edit
                      </Button>

                      <Button
                        variant="danger-ghost"
                        size="xs"
                        icon
                        disabled={busy || testing}
                        aria-label="Delete {rule.domain}"
                        title="Delete {rule.domain}"
                        onclick={() => handleDeleteDDNS(rule)}
                      >
                        <Icon name="trash" size={13.5} />
                      </Button>
                    </div>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </div>
  </div>

  <!-- Webhooks Panel -->
  <div
    id="panel-webhooks"
    role="tabpanel"
    aria-labelledby="tab-webhooks"
    hidden={activeTab !== "webhooks" ? "until-found" : undefined}
    onbeforematch={() => selectTab("webhooks")}
    class="min-w-0 {activeTab !== 'webhooks' ? 'pointer-events-none' : ''}"
  >
    <div class="px-4 pt-4 pb-8 md:px-6">
      {#if loading && webhookItems.length === 0}
        <div class="rounded-xl border border-border bg-card p-6 shadow-panel" aria-busy="true">
          <div class="flex flex-col gap-3">
            {#each [1, 2, 3] as idx (idx)}
              <div class="h-11 rounded-lg bg-muted"></div>
            {/each}
          </div>
        </div>
      {:else if loadError && webhookItems.length === 0}
        <div class="rounded-xl border border-border bg-card shadow-panel">
          <Empty icon="alert" title="Couldn't load webhooks">
            {loadError}
            {#snippet action()}
              <Button onclick={() => load(true)}>Retry</Button>
            {/snippet}
          </Empty>
        </div>
      {:else if webhookItems.length === 0}
        <div class="rounded-xl border border-border bg-card shadow-panel">
          <Empty icon="webhook" title="No HTTP webhooks yet">
            Trigger downstream automation, firewall reloads, or chat notifications whenever an IAM host changes IP.
            {#snippet action()}
              <Button
                variant="primary"
                onclick={() => {
                  webhookModalMode = "create";
                  webhookModalItem = null;
                  webhookModalOpen = true;
                }}
              >
                <Icon name="plus" size={14} />
                Create Webhook
              </Button>
            {/snippet}
          </Empty>
        </div>
      {:else if filteredWebhooks.length === 0}
        <div class="rounded-xl border border-border bg-card shadow-panel">
          <Empty icon="search" title="No matching webhooks">
            No webhooks matched "{query}".
            {#snippet action()}
              <Button onclick={() => (query = "")}>Clear filter</Button>
            {/snippet}
          </Empty>
        </div>
      {:else}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div
          tabindex="0"
          role="region"
          aria-label="HTTP webhooks"
          class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
        >
          <table class="who-resp-table w-full text-left text-sm">
            <caption class="sr-only">HTTP webhooks</caption>
            <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
              <tr>
                <th scope="col" class="px-4 py-2.5 font-medium">Endpoint</th>
                <th scope="col" class="px-3 py-2.5 font-medium">IAM</th>
                <th scope="col" class="px-3 py-2.5 font-medium">Headers</th>
                <th scope="col" class="px-3 py-2.5 font-medium">Enabled</th>
                <th scope="col" class="px-3 py-2.5 font-medium">Last Delivery</th>
                <th scope="col" class="px-4 py-2.5 text-right font-medium">Actions</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border">
              {#each filteredWebhooks as hook (hook.id)}
                {@const headerKeys = Object.keys(hook.headers ?? {})}
                {@const busy = busyWebhookId === hook.id}
                {@const testing = testingWebhookId === hook.id}
                <tr class="transition-colors hover:bg-muted/35">
                  <th scope="row" class="max-w-md px-4 py-3 font-normal">
                    <div class="flex min-w-0 items-center gap-2">
                      <Tag tone="brand" class="font-mono">{hook.method}</Tag>
                      <CopyText inline value={hook.url} label="Copy webhook URL" class="min-w-0" />
                    </div>
                  </th>

                  <td data-col="IAM" class="px-3 py-3 whitespace-nowrap">
                    <button
                      type="button"
                      onclick={() => openRecordDrawer(hook.iam)}
                      class="inline-flex items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-xs text-foreground transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60"
                    >
                      {hook.iam}
                    </button>
                  </td>

                  <td data-col="Headers" class="px-3 py-3 whitespace-nowrap">
                    {#if headerKeys.length > 0}
                      <Tag tone="outline" class="tabular-nums">
                        {headerKeys.length} {headerKeys.length === 1 ? "header" : "headers"}
                      </Tag>
                    {:else}
                      <span class="text-xs text-faint-foreground">None</span>
                    {/if}
                  </td>

                  <td data-col="Enabled" class="px-3 py-3 whitespace-nowrap">
                    <Switch
                      checked={hook.enabled}
                      disabled={busy}
                      label="Webhook to {hook.url}"
                      onchange={(next) => handleToggleWebhook(hook, next)}
                    />
                  </td>

                  <td data-col="Last Delivery" class="px-3 py-3">
                    {#if hook.lastDelivery}
                      <div class="flex flex-col items-start gap-1">
                        <div class="flex flex-wrap items-center gap-1.5">
                          <Tag
                            tone={hook.lastDelivery.status === "ok" ? "success" : "danger"}
                            dot
                            class="tabular-nums"
                          >
                            {deliveryStatusLabel(hook.lastDelivery)}
                          </Tag>
                          <span
                            class="text-xs tabular-nums text-muted-foreground"
                            title={formatDateTime(hook.lastDelivery.createdAt)}
                          >
                            {formatRelative(hook.lastDelivery.createdAt)}
                          </span>
                        </div>
                        {#if hook.lastDelivery.error}
                          <span class="max-w-xs truncate font-mono text-[11px] text-error" title={hook.lastDelivery.error}>
                            {hook.lastDelivery.error}
                          </span>
                        {/if}
                      </div>
                    {:else}
                      <span class="text-xs text-faint-foreground">Never</span>
                    {/if}
                  </td>

                  <td data-col="Actions" class="px-4 py-3 text-right whitespace-nowrap">
                    <div class="inline-flex flex-wrap items-center justify-end gap-1">
                      <Button
                        variant="secondary"
                        size="xs"
                        loading={testing}
                        disabled={busy}
                        aria-label="Send Test to {hook.url}"
                        onclick={() => handleTestWebhook(hook)}
                      >
                        <Icon name="bolt" size={12.5} />
                        Send Test
                      </Button>

                      <Button
                        variant="ghost"
                        size="xs"
                        disabled={busy || testing}
                        aria-label="Edit webhook {hook.url}"
                        onclick={() => {
                          webhookModalMode = "edit";
                          webhookModalItem = hook;
                          webhookModalOpen = true;
                        }}
                      >
                        <Icon name="edit" size={12.5} />
                        Edit
                      </Button>

                      <Button
                        variant="danger-ghost"
                        size="xs"
                        icon
                        disabled={busy || testing}
                        aria-label="Delete webhook {hook.url}"
                        title="Delete webhook"
                        onclick={() => handleDeleteWebhook(hook)}
                      >
                        <Icon name="trash" size={13.5} />
                      </Button>
                    </div>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </div>
  </div>
</div>

<DDNSModal
  bind:open={ddnsModalOpen}
  mode={ddnsModalMode}
  rule={ddnsModalRule}
  {existingRecords}
  {secrets}
  onsecretcreated={(created) => {
    if (!secrets.some((s) => s.id === created.id)) {
      secrets = [...secrets, created];
    }
  }}
/>

<WebhookModal
  bind:open={webhookModalOpen}
  mode={webhookModalMode}
  webhook={webhookModalItem}
  {existingRecords}
/>

<style>
  .who-tablist {
    scrollbar-width: none;
  }

  .who-tab {
    color: var(--muted-foreground);
  }

  .who-tab:hover {
    color: var(--foreground);
  }

  /* Selected tab styled directly from [aria-selected="true"] with a pseudo-element border
     so Forced Colors Mode preserves the active indicator without changing tab dimensions. */
  .who-tab[aria-selected="true"] {
    color: var(--foreground);
  }

  .who-tab[aria-selected="true"]::after {
    content: "";
    position: absolute;
    inset: auto 0 0;
    border-block-end: 2px solid var(--foreground);
  }

  .who-table-region {
    container-type: inline-size;
  }

  .who-resp-table {
    border-collapse: separate;
    border-spacing: 0;
  }

  @container (width < 680px) {
    .who-resp-table,
    .who-resp-table tbody,
    .who-resp-table tr,
    .who-resp-table th,
    .who-resp-table td {
      display: block;
    }

    .who-resp-table thead {
      display: none;
    }

    .who-resp-table tbody tr {
      padding-block: 0.35rem;
    }

    .who-resp-table tbody th {
      padding-bottom: 0.35rem;
    }

    .who-resp-table tbody td {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 0.75rem;
      padding: 0.35rem 1rem;
      text-align: right;
    }

    .who-resp-table tbody td::before {
      content: attr(data-col);
      font-size: 0.72rem;
      font-weight: 500;
      color: var(--muted-foreground);
      text-align: left;
      flex-shrink: 0;
    }
  }
</style>
