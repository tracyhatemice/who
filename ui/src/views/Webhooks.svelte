<script>
import { untrack } from "svelte";
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Empty from "../components/Empty.svelte";
import FilterBar from "../components/FilterBar.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Pagination from "../components/Pagination.svelte";
import Switch from "../components/Switch.svelte";
import Tag from "../components/Tag.svelte";
import {
  deleteWebhook,
  listRecords,
  listWebhooks,
  testWebhook,
  updateWebhook,
} from "../lib/api.js";
import { matchesClientFilters } from "../lib/filterQuery.js";
import {
  deliveryStatusLabel,
  formatDateTime,
  formatDurationMs,
  formatRelative,
} from "../lib/format.js";
import { paginateSlice } from "../lib/pagination.js";
import {
  app,
  bumpDataVersion,
  openRecordDrawer,
} from "../lib/state.svelte.js";
import { confirmDialog, toast } from "../lib/toast.svelte.js";
import WebhookModal from "./WebhookModal.svelte";

const FILTER_SCHEMA = [
  { key: "iam", label: "IAM", description: "Target IAM record" },
  {
    key: "method",
    label: "Method",
    description: "HTTP method",
    options: ["POST", "PUT", "PATCH", "GET", "DELETE", "HEAD"],
  },
  { key: "url", label: "URL", description: "Webhook endpoint URL" },
  {
    key: "status",
    label: "Status",
    description: "Rule state or last delivery",
    options: [
      { value: "enabled", label: "enabled", description: "Webhook active" },
      { value: "paused", label: "paused", description: "Webhook paused" },
      { value: "ok", label: "ok", description: "Last delivery succeeded" },
      { value: "error", label: "error", description: "Last delivery failed" },
    ],
  },
];

const WEBHOOK_MATCHERS = {
  iam: (w, v) => w.iam.toLowerCase().includes(v.toLowerCase()),
  method: (w, v) => (w.method || "").toLowerCase() === v.toLowerCase(),
  url: (w, v) => (w.url || "").toLowerCase().includes(v.toLowerCase()),
  status: (w, v) => {
    const q = v.toLowerCase();
    if (q === "enabled") return Boolean(w.enabled);
    if (q === "paused") return !w.enabled;
    if (q === "ok") return w.lastDelivery?.status === "ok";
    if (q === "error") return w.lastDelivery?.status === "error";
    return false;
  },
  text: (w) => [
    w.iam,
    w.url,
    w.method,
    ...Object.keys(w.headers ?? {}),
    w.lastDelivery?.error,
  ],
};

let webhooks = $state([]);
let existingRecords = $state([]);
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");
let filterChips = $state([]);
let filterText = $state("");
let page = $state(1);
let pageSize = $state(25);

let busyId = $state(null);
let testingId = $state(null);

let modalOpen = $state(false);
let modalMode = $state("create");
let modalItem = $state(null);

let reqSeq = 0;

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else if (!webhooks.length) loading = true;

  try {
    const [whRes, recRes] = await Promise.all([listWebhooks(), listRecords()]);
    if (seq !== reqSeq) return;
    webhooks = whRes?.items ?? [];
    existingRecords = recRes?.items ?? [];
    loadError = "";
  } catch (err) {
    if (seq !== reqSeq) return;
    loadError = err?.message || "Failed to load webhooks.";
    if (isManual) toast.error("Failed to refresh webhooks", loadError);
  } finally {
    if (seq === reqSeq) {
      loading = false;
      refreshing = false;
    }
  }
}

$effect(() => {
  app.dataVersion;
  untrack(() => load(false));
});

const facets = $derived.by(() => {
  const iams = new Set();
  const urls = new Set();
  const methods = new Set();
  for (const w of webhooks) {
    if (w.iam) iams.add(w.iam);
    if (w.url) urls.add(w.url);
    if (w.method) methods.add(w.method);
  }
  return {
    iam: [...iams].sort(),
    url: [...urls].sort(),
    method: [...methods].sort(),
  };
});

const filteredWebhooks = $derived.by(() =>
  webhooks.filter((w) =>
    matchesClientFilters(w, filterChips, filterText, WEBHOOK_MATCHERS),
  ),
);

const paged = $derived(paginateSlice(filteredWebhooks, page, pageSize));

$effect(() => {
  if (page !== paged.page) {
    page = paged.page;
  }
});

const hasActiveFilters = $derived(
  filterChips.length > 0 || Boolean(filterText.trim()),
);

function resetFilters() {
  filterChips = [];
  filterText = "";
  page = 1;
}

function openCreate() {
  modalMode = "create";
  modalItem = null;
  modalOpen = true;
}

async function handleToggle(hook, nextEnabled) {
  busyId = hook.id;
  try {
    await updateWebhook(hook.id, {
      iam: hook.iam,
      url: hook.url,
      method: hook.method,
      enabled: nextEnabled,
    });
    toast.success(`${nextEnabled ? "Enabled" : "Paused"} webhook`, hook.url);
    bumpDataVersion();
  } catch (err) {
    toast.error("Couldn't update webhook", err?.message);
    load(false);
  } finally {
    busyId = null;
  }
}

async function handleTest(hook) {
  testingId = hook.id;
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
    testingId = null;
  }
}

async function handleDelete(hook) {
  const ok = await confirmDialog({
    title: "Delete webhook?",
    description: `Outbound ${hook.method} notifications to ${hook.url} for ${hook.iam} will be permanently removed.`,
    confirmText: "Delete Webhook",
    danger: true,
  });
  if (!ok) return;

  busyId = hook.id;
  try {
    await deleteWebhook(hook.id);
    toast.success("Deleted webhook", hook.url);
    bumpDataVersion();
  } catch (err) {
    toast.error("Failed to delete webhook", err?.message);
  } finally {
    busyId = null;
  }
}
</script>

<PageHeader
  title="Webhooks"
  description="Outbound HTTP webhook notifications triggered on IP changes."
>
  {#snippet actions()}
    <Button
      variant="ghost"
      size="sm"
      leadingIcon="refresh"
      spinLeading
      loading={refreshing}
      onclick={() => load(true)}
    >
      <span class="hidden sm:inline">Refresh</span>
    </Button>
    <Button variant="primary" size="sm" onclick={openCreate}>
      <Icon name="plus" size={14} />
      New Webhook
    </Button>
  {/snippet}

  <FilterBar
    schema={FILTER_SCHEMA}
    bind:chips={filterChips}
    bind:text={filterText}
    {facets}
    label="Filter webhooks"
    placeholder="Filter webhooks (iam: method: url: status:) or search…"
    onchange={() => (page = 1)}
  />
</PageHeader>

<div class="flex flex-col gap-3 px-4 pt-4 pb-8 md:px-6">
  {#if loading && webhooks.length === 0}
    <div class="rounded-xl border border-border bg-card p-6 shadow-panel" aria-busy="true">
      <div class="flex flex-col gap-3">
        {#each [1, 2, 3] as idx (idx)}
          <div class="h-11 rounded-lg bg-muted"></div>
        {/each}
      </div>
    </div>
  {:else if loadError && webhooks.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="alert" title="Couldn't load webhooks">
        {loadError}
        {#snippet action()}
          <Button onclick={() => load(true)}>Retry</Button>
        {/snippet}
      </Empty>
    </div>
  {:else if webhooks.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="webhook" title="No HTTP webhooks yet">
        Trigger downstream automation, firewall reloads, or chat notifications whenever an IAM host changes IP.
        {#snippet action()}
          <Button variant="primary" onclick={openCreate}>
            <Icon name="plus" size={14} />
            Create Webhook
          </Button>
        {/snippet}
      </Empty>
    </div>
  {:else if filteredWebhooks.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="search" title="No matching webhooks">
        No webhooks matched your current search or filter criteria.
        {#snippet action()}
          {#if hasActiveFilters}
            <Button onclick={resetFilters}>Clear filters</Button>
          {/if}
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
          {#each paged.items as hook (hook.id)}
            {@const headerKeys = Object.keys(hook.headers ?? {})}
            {@const busy = busyId === hook.id}
            {@const testing = testingId === hook.id}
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
                  onchange={(next) => handleToggle(hook, next)}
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
                    leadingIcon="bolt"
                    iconSize={12.5}
                    loading={testing}
                    disabled={busy}
                    aria-label="Test {hook.url}"
                    title="Send test webhook request"
                    onclick={() => handleTest(hook)}
                  >
                    Test
                  </Button>

                  <Button
                    variant="ghost"
                    size="xs"
                    disabled={busy || testing}
                    aria-label="Edit {hook.url}"
                    onclick={() => {
                      modalMode = "edit";
                      modalItem = hook;
                      modalOpen = true;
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
                    aria-label="Delete {hook.url}"
                    title="Delete webhook"
                    onclick={() => handleDelete(hook)}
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

    <Pagination
      total={paged.total}
      page={paged.page}
      pageSize={paged.pageSize}
      onpagechange={(nextPage) => (page = nextPage)}
      onpagesizechange={(nextSize) => {
        pageSize = nextSize;
        page = 1;
      }}
    />
  {/if}
</div>

<WebhookModal
  bind:open={modalOpen}
  mode={modalMode}
  webhook={modalItem}
  {existingRecords}
/>

<style>
  .who-table-region {
    container-type: inline-size;
  }

  .who-resp-table {
    border-collapse: separate;
    border-spacing: 0;
  }

  .who-resp-table thead {
    position: sticky;
    inset-block-start: 0;
    z-index: 1;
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
