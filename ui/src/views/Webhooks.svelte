<script>
import { untrack } from "svelte";
import ActionMenu from "../components/ActionMenu.svelte";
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
  deliveryOutcomeLabel,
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
import WebhookDrawer from "./WebhookDrawer.svelte";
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
let selectedId = $state(null);

let modalOpen = $state(false);
let modalMode = $state("create");
let modalItem = $state(null);

const selectedWebhook = $derived(
  webhooks.find((w) => w.id === selectedId) ?? null,
);

let reqSeq = 0;

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else if (!webhooks.length) loading = true;

  try {
    const [whRes, recRes] = await Promise.all([listWebhooks(), listRecords()]);
    if (seq !== reqSeq) return;
    webhooks = whRes?.items ?? [];
    if (selectedId !== null && !webhooks.some((h) => h.id === selectedId)) {
      selectedId = null;
    }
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
    if (selectedId === hook.id) selectedId = null;
    toast.success("Deleted webhook", hook.url);
    bumpDataVersion();
  } catch (err) {
    toast.error("Failed to delete webhook", err?.message);
  } finally {
    busyId = null;
  }
}

function openEdit(hook) {
  modalMode = "edit";
  modalItem = hook;
  modalOpen = true;
}

function handleRowKeydown(e, hook) {
  if (e.target !== e.currentTarget) return;
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    selectedId = hook.id;
  }
}

function buildCompactMenu(hook, busy, testing) {
  return [
    {
      id: "inspect",
      label: "Inspect Details",
      icon: "info",
      disabled: busy,
      onclick: () => (selectedId = hook.id),
    },
    {
      id: "test",
      label: "Send Test Request",
      icon: "bolt",
      disabled: busy || testing,
      onclick: () => handleTest(hook),
    },
    {
      id: "toggle",
      label: hook.enabled ? "Pause Webhook" : "Enable Webhook",
      icon: hook.enabled ? "lock" : "unlock",
      disabled: busy,
      onclick: () => handleToggle(hook, !hook.enabled),
    },
    {
      id: "edit",
      label: "Edit",
      icon: "edit",
      disabled: busy || testing,
      onclick: () => openEdit(hook),
    },
    {
      id: "delete",
      label: "Delete Webhook",
      icon: "trash",
      danger: true,
      disabled: busy || testing,
      dividerBefore: true,
      onclick: () => handleDelete(hook),
    },
  ];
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
      <table class="who-table w-full text-left text-sm">
        <caption class="sr-only">HTTP webhooks</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">Endpoint</th>
            <th scope="col" class="w-[19%] px-2.5 py-2.5 font-medium">IAM</th>
            <th scope="col" class="who-col-wide w-[92px] px-2.5 py-2.5 font-medium">Headers</th>
            <th scope="col" class="who-col-med w-[74px] px-2.5 py-2.5 font-medium">Enabled</th>
            <th scope="col" class="w-[154px] px-2.5 py-2.5 font-medium">Last Delivery</th>
            <th scope="col" class="who-col-actions w-[176px] pl-2 pr-3 py-2.5 text-right font-medium">Actions</th>
          </tr>
        </thead>
        <tbody>
          {#each paged.items as hook (hook.id)}
            {@const headerKeys = Object.keys(hook.headers ?? {})}
            {@const busy = busyId === hook.id}
            {@const testing = testingId === hook.id}
            <tr
              tabindex="0"
              aria-label="Inspect webhook {hook.method} {hook.url}"
              onclick={() => (selectedId = hook.id)}
              onkeydown={(e) => handleRowKeydown(e, hook)}
              class="cursor-pointer transition-colors hover:bg-muted/45 focus-visible:bg-muted/55 focus-visible:outline-none"
            >
              <th scope="row" class="who-slot-primary px-4 py-3 font-normal" title="{hook.method} {hook.url}">
                <div class="flex min-w-0 flex-nowrap items-center gap-1.5">
                  <Tag tone="brand" class="font-mono">{hook.method}</Tag>
                  <span class="min-w-0 flex-1 truncate font-mono text-xs font-semibold text-foreground">
                    {hook.url}
                  </span>
                  <CopyText
                    iconOnly
                    value={hook.url}
                    label="Copy webhook URL"
                    class="who-copy-trail"
                  />
                </div>
              </th>

              <td data-col="IAM" class="who-slot-secondary px-2.5 py-3" title={hook.iam}>
                <button
                  type="button"
                  onclick={(e) => {
                    e.stopPropagation();
                    openRecordDrawer(hook.iam);
                  }}
                  class="who-iam-wide max-w-full min-w-0 items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-xs text-foreground transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60"
                >
                  <span class="truncate">{hook.iam}</span>
                </button>
                <span class="who-iam-narrow truncate font-mono text-xs text-muted-foreground">
                  {hook.iam}
                </span>
              </td>

              <td data-col="Headers" class="who-col-wide px-2.5 py-3 whitespace-nowrap">
                {#if headerKeys.length > 0}
                  <Tag tone="outline" class="tabular-nums">
                    {headerKeys.length} {headerKeys.length === 1 ? "header" : "headers"}
                  </Tag>
                {:else}
                  <span class="text-xs text-faint-foreground">None</span>
                {/if}
              </td>

              <td
                data-col="Enabled"
                class="who-col-med px-2.5 py-3 whitespace-nowrap"
                onclick={(e) => e.stopPropagation()}
              >
                <Switch
                  checked={hook.enabled}
                  disabled={busy}
                  label="Webhook to {hook.url}"
                  onchange={(next) => handleToggle(hook, next)}
                />
              </td>

              <td data-col="Last Delivery" class="who-slot-meta px-2.5 py-3">
                {#if hook.lastDelivery}
                  <div class="who-iam-wide min-w-0">
                    <div
                      class="flex min-w-0 flex-col items-start gap-0.5"
                      title={hook.lastDelivery.error || formatDateTime(hook.lastDelivery.createdAt)}
                    >
                      <Tag
                        tone={hook.lastDelivery.status === "ok" ? "success" : "danger"}
                        dot
                        class="tabular-nums"
                      >
                        {deliveryStatusLabel(hook.lastDelivery)}
                      </Tag>
                      <span class="text-xs tabular-nums text-muted-foreground">
                        {formatRelative(hook.lastDelivery.createdAt)}
                      </span>
                    </div>
                  </div>
                  <div class="who-iam-narrow">
                    <Tag
                      tone={hook.lastDelivery.status === "ok" ? "success" : "danger"}
                      dot
                      class="tabular-nums"
                    >
                      {deliveryOutcomeLabel(hook.lastDelivery)}
                    </Tag>
                  </div>
                {:else}
                  <div class="who-iam-wide">
                    <span class="text-xs text-faint-foreground">
                      {hook.enabled ? "Never" : "Paused"}
                    </span>
                  </div>
                  <div class="who-iam-narrow">
                    <Tag tone="neutral">{hook.enabled ? "Never" : "Paused"}</Tag>
                  </div>
                {/if}
              </td>

              <td
                data-col="Actions"
                class="who-slot-trail who-col-actions pl-2 pr-3 py-3 text-right whitespace-nowrap"
                onclick={(e) => e.stopPropagation()}
              >
                <div class="who-actions-desktop">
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
                    onclick={() => openEdit(hook)}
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

                <div class="who-actions-compact">
                  <ActionMenu
                    label="Actions for {hook.url}"
                    disabled={busy}
                    items={buildCompactMenu(hook, busy, testing)}
                  />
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

<WebhookDrawer
  webhook={selectedWebhook}
  busy={selectedWebhook ? busyId === selectedWebhook.id : false}
  testing={selectedWebhook ? testingId === selectedWebhook.id : false}
  onclose={() => (selectedId = null)}
  ontoggle={handleToggle}
  ontest={handleTest}
  onedit={openEdit}
  ondelete={handleDelete}
/>

<WebhookModal
  bind:open={modalOpen}
  mode={modalMode}
  webhook={modalItem}
  {existingRecords}
/>
