<script>
import { untrack } from "svelte";
import ActionMenu from "../components/ActionMenu.svelte";
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Dialog from "../components/Dialog.svelte";
import Empty from "../components/Empty.svelte";
import FilterBar from "../components/FilterBar.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Pagination from "../components/Pagination.svelte";
import Switch from "../components/Switch.svelte";
import Tag from "../components/Tag.svelte";
import {
  deleteTouch,
  listRecords,
  listTouch,
  updateTouch,
  writeTouchNow,
} from "../lib/api.js";
import { copyToClipboard } from "../lib/clipboard.js";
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
import TouchDrawer from "./TouchDrawer.svelte";
import TouchModal from "./TouchModal.svelte";

const FILTER_SCHEMA = [
  { key: "iam", label: "IAM", description: "Target IAM record or alias" },
  { key: "path", label: "Path", description: "Output JSON file path" },
  { key: "ip", label: "IP", description: "Resolved IP address" },
  {
    key: "status",
    label: "Status",
    description: "Rule state or last write",
    options: [
      { value: "enabled", label: "enabled", description: "Rule active" },
      { value: "paused", label: "paused", description: "Rule paused" },
      { value: "ok", label: "ok", description: "Last write succeeded" },
      { value: "error", label: "error", description: "Last write failed" },
    ],
  },
];

const TOUCH_MATCHERS = {
  iam: (t, v) => t.iam.toLowerCase().includes(v.toLowerCase()),
  path: (t, v) => (t.path || "").toLowerCase().includes(v.toLowerCase()),
  ip: (t, v) =>
    (t.preview?.ip ?? []).some((addr) =>
      addr.toLowerCase().includes(v.toLowerCase()),
    ),
  status: (t, v) => {
    const q = v.toLowerCase();
    if (q === "enabled") return Boolean(t.enabled);
    if (q === "paused") return !t.enabled;
    if (q === "ok") return t.lastDelivery?.status === "ok";
    if (q === "error") return t.lastDelivery?.status === "error";
    return false;
  },
  text: (t) => [
    t.iam,
    t.path,
    ...(t.preview?.ip ?? []),
    t.lastDelivery?.error,
  ],
};

let items = $state([]);
let existingRecords = $state([]);
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");
let filterChips = $state([]);
let filterText = $state("");
let page = $state(1);
let pageSize = $state(25);

let busyId = $state(null);
let writingId = $state(null);
let selectedId = $state(null);

let modalOpen = $state(false);
let modalMode = $state("create");
let modalItem = $state(null);

let previewItem = $state(null);
let previewCopied = $state(false);

const selectedTouch = $derived(items.find((t) => t.id === selectedId) ?? null);

let reqSeq = 0;

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else if (!items.length) loading = true;

  try {
    const [touchRes, recRes] = await Promise.all([listTouch(), listRecords()]);
    if (seq !== reqSeq) return;
    items = touchRes?.items ?? [];
    if (selectedId !== null && !items.some((t) => t.id === selectedId)) {
      selectedId = null;
    }
    existingRecords = recRes?.items ?? [];
    if (previewItem) {
      const updated = items.find((t) => t.id === previewItem.id);
      if (updated) previewItem = updated;
    }
    loadError = "";
  } catch (err) {
    if (seq !== reqSeq) return;
    loadError = err?.message || "Failed to load touch files.";
    if (isManual) toast.error("Failed to refresh touch files", loadError);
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
  const paths = new Set();
  const ips = new Set();
  for (const t of items) {
    if (t.iam) iams.add(t.iam);
    if (t.path) paths.add(t.path);
    for (const addr of t.preview?.ip ?? []) {
      if (addr) ips.add(addr);
    }
  }
  return {
    iam: [...iams].sort(),
    path: [...paths].sort(),
    ip: [...ips].sort(),
  };
});

const filteredItems = $derived.by(() =>
  items.filter((t) =>
    matchesClientFilters(t, filterChips, filterText, TOUCH_MATCHERS),
  ),
);

const paged = $derived(paginateSlice(filteredItems, page, pageSize));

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

const formattedPreviewJson = $derived(
  previewItem?.preview
    ? JSON.stringify(previewItem.preview, null, 2)
    : "",
);

async function copyPreviewJson() {
  if (!formattedPreviewJson) return;
  try {
    const ok = await copyToClipboard(formattedPreviewJson);
    if (!ok) return;
    previewCopied = true;
    setTimeout(() => {
      previewCopied = false;
    }, 1500);
  } catch {
    toast.error("Failed to copy JSON preview");
  }
}

async function handleToggle(item, nextEnabled) {
  busyId = item.id;
  try {
    await updateTouch(item.id, {
      iam: item.iam,
      path: item.path,
      enabled: nextEnabled,
    });
    toast.success(
      `${nextEnabled ? "Enabled" : "Paused"} touch file`,
      item.path,
    );
    bumpDataVersion();
  } catch (err) {
    toast.error("Couldn't update touch file", err?.message);
    load(false);
  } finally {
    busyId = null;
  }
}

async function handleWriteNow(item) {
  writingId = item.id;
  try {
    const res = await writeTouchNow(item.id);
    if (res.status === "ok") {
      toast.success(
        `Wrote touch file (${formatDurationMs(res.durationMs)})`,
        item.path,
      );
      if (previewItem?.id === item.id && res.preview) {
        previewItem = { ...previewItem, preview: res.preview };
      }
    } else {
      toast.error(`Failed to write ${item.path}`, res.error || "Disk write failed");
    }
    bumpDataVersion();
  } catch (err) {
    toast.error(`Failed to write ${item.path}`, err?.message);
  } finally {
    writingId = null;
  }
}

async function handleDelete(item) {
  const ok = await confirmDialog({
    title: `Delete touch file rule?`,
    description: `who will stop updating ${item.path}. Any existing file on disk is left untouched.`,
    confirmText: "Delete Rule",
    danger: true,
  });
  if (!ok) return;

  busyId = item.id;
  try {
    await deleteTouch(item.id);
    if (previewItem?.id === item.id) previewItem = null;
    if (selectedId === item.id) selectedId = null;
    toast.success("Deleted touch file rule", item.path);
    bumpDataVersion();
  } catch (err) {
    toast.error("Failed to delete touch file rule", err?.message);
  } finally {
    busyId = null;
  }
}

function openEdit(item) {
  modalMode = "edit";
  modalItem = item;
  modalOpen = true;
}

function handleRowKeydown(e, item) {
  if (e.target !== e.currentTarget) return;
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    selectedId = item.id;
  }
}

function buildCompactMenu(item, busy, writing) {
  return [
    {
      id: "inspect",
      label: "Inspect Details",
      icon: "info",
      disabled: busy,
      onclick: () => (selectedId = item.id),
    },
    {
      id: "write",
      label: "Write Now",
      icon: "persist",
      disabled: busy || writing,
      onclick: () => handleWriteNow(item),
    },
    {
      id: "preview",
      label: "Preview JSON",
      icon: "file",
      disabled: busy,
      onclick: () => (previewItem = item),
    },
    {
      id: "toggle",
      label: item.enabled ? "Pause Rule" : "Enable Rule",
      icon: item.enabled ? "lock" : "unlock",
      disabled: busy,
      onclick: () => handleToggle(item, !item.enabled),
    },
    {
      id: "edit",
      label: "Edit",
      icon: "edit",
      disabled: busy || writing,
      onclick: () => openEdit(item),
    },
    {
      id: "delete",
      label: "Delete Rule",
      icon: "trash",
      danger: true,
      disabled: busy || writing,
      dividerBefore: true,
      onclick: () => handleDelete(item),
    },
  ];
}
</script>

<PageHeader
  title="Touch Files"
  description="Local JSON mirror files written atomically when records or aliases change."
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
    <Button
      variant="primary"
      size="sm"
      onclick={() => {
        modalMode = "create";
        modalItem = null;
        modalOpen = true;
      }}
    >
      <Icon name="plus" size={14} />
      New Touch File
    </Button>
  {/snippet}

  <FilterBar
    schema={FILTER_SCHEMA}
    bind:chips={filterChips}
    bind:text={filterText}
    {facets}
    label="Filter touch files"
    placeholder="Filter touch files (iam: path: ip: status:) or search…"
    onchange={() => (page = 1)}
  />
</PageHeader>

<div class="flex flex-col gap-3 px-4 pt-4 pb-8 md:px-6">
  {#if loading && items.length === 0}
    <div class="rounded-xl border border-border bg-card p-6 shadow-panel" aria-busy="true">
      <div class="flex flex-col gap-3">
        {#each [1, 2, 3] as idx (idx)}
          <div class="h-11 rounded-lg bg-muted"></div>
        {/each}
      </div>
    </div>
  {:else if loadError && items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="alert" title="Couldn't load touch files">
        {loadError}
        {#snippet action()}
          <Button onclick={() => load(true)}>Retry</Button>
        {/snippet}
      </Empty>
    </div>
  {:else if items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="file" title="No touch files configured">
        Mirror any IAM record or multi-host alias into a local JSON file (<code class="font-mono text-xs">&#123;"iam","ip","last_update"&#125;</code>) for sidecars, reverse proxies, or firewall scripts.
        {#snippet action()}
          <Button
            variant="primary"
            onclick={() => {
              modalMode = "create";
              modalItem = null;
              modalOpen = true;
            }}
          >
            <Icon name="plus" size={14} />
            Create Touch File
          </Button>
        {/snippet}
      </Empty>
    </div>
  {:else if filteredItems.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="search" title="No matching touch files">
        No touch files matched your current search or filter.
        {#snippet action()}
          {#if hasActiveFilters}
            <Button onclick={resetFilters}>Reset filters</Button>
          {/if}
        {/snippet}
      </Empty>
    </div>
  {:else}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div
      tabindex="0"
      role="region"
      aria-label="Touch file rules"
      class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
    >
      <table class="who-table w-full text-left text-sm">
        <caption class="sr-only">Touch file rules</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">File Path</th>
            <th scope="col" class="w-[17%] px-2.5 py-2.5 font-medium">IAM</th>
            <th scope="col" class="who-col-wide w-[17%] px-2.5 py-2.5 font-medium">Resolved IPs</th>
            <th scope="col" class="who-col-med w-[74px] px-2.5 py-2.5 font-medium">Enabled</th>
            <th scope="col" class="w-[130px] px-2.5 py-2.5 font-medium">Last Write</th>
            <th scope="col" class="who-col-actions w-[244px] pl-2 pr-3 py-2.5 text-right font-medium">Actions</th>
          </tr>
        </thead>
        <tbody>
          {#each paged.items as item (item.id)}
            {@const busy = busyId === item.id}
            {@const writing = writingId === item.id}
            {@const resolvedCount = item.preview?.ip?.length ?? 0}
            <tr
              tabindex="0"
              aria-label="Inspect touch file {item.path}"
              onclick={() => (selectedId = item.id)}
              onkeydown={(e) => handleRowKeydown(e, item)}
              class="cursor-pointer transition-colors hover:bg-muted/45 focus-visible:bg-muted/55 focus-visible:outline-none"
            >
              <th scope="row" class="who-slot-primary px-4 py-3 font-normal" title={item.path}>
                <div class="flex min-w-0 items-center gap-1">
                  <span class="min-w-0 truncate font-mono text-xs font-semibold text-foreground">
                    {item.path}
                  </span>
                  <CopyText
                    iconOnly
                    value={item.path}
                    label="Copy file path"
                    class="who-copy-trail"
                  />
                </div>
              </th>

              <td data-col="IAM" class="who-slot-secondary px-2.5 py-3" title={item.iam}>
                <button
                  type="button"
                  onclick={(e) => {
                    e.stopPropagation();
                    openRecordDrawer(item.iam);
                  }}
                  class="who-iam-wide max-w-full min-w-0 items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-xs text-foreground transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60"
                >
                  <span class="truncate">{item.iam}</span>
                </button>
                <span class="who-iam-narrow truncate font-mono text-xs text-muted-foreground">
                  {item.iam}
                </span>
              </td>

              <td
                data-col="Resolved IPs"
                class="who-col-wide px-2.5 py-3"
                title={resolvedCount > 0 ? item.preview.ip.join(", ") : undefined}
              >
                {#if resolvedCount > 0}
                  <div class="flex min-w-0 flex-nowrap items-center gap-1">
                    <code class="min-w-0 truncate font-mono text-xs tabular-nums text-foreground">
                      {item.preview.ip[0]}
                    </code>
                    {#if resolvedCount > 1}
                      <Tag tone="outline" class="tabular-nums">
                        +{resolvedCount - 1}
                      </Tag>
                    {/if}
                  </div>
                {:else}
                  <Tag tone="neutral" class="font-mono">[]</Tag>
                {/if}
              </td>

              <td
                data-col="Enabled"
                class="who-col-med px-2.5 py-3 whitespace-nowrap"
                onclick={(e) => e.stopPropagation()}
              >
                <Switch
                  checked={item.enabled}
                  disabled={busy}
                  label="Touch file {item.path}"
                  onchange={(next) => handleToggle(item, next)}
                />
              </td>

              <td data-col="Last Write" class="who-slot-meta px-2.5 py-3">
                {#if item.lastDelivery}
                  <div class="who-iam-wide min-w-0">
                    <div
                      class="flex min-w-0 flex-col items-start gap-0.5"
                      title={item.lastDelivery.error || formatDateTime(item.lastDelivery.createdAt)}
                    >
                      <Tag
                        tone={item.lastDelivery.status === "ok" ? "success" : "danger"}
                        dot
                        class="tabular-nums"
                      >
                        {deliveryStatusLabel(item.lastDelivery)}
                      </Tag>
                      <span class="text-xs tabular-nums text-muted-foreground">
                        {formatRelative(item.lastDelivery.createdAt)}
                      </span>
                    </div>
                  </div>
                  <div class="who-iam-narrow">
                    <Tag
                      tone={item.lastDelivery.status === "ok" ? "success" : "danger"}
                      dot
                      class="tabular-nums"
                    >
                      {deliveryOutcomeLabel(item.lastDelivery)}
                    </Tag>
                  </div>
                {:else}
                  <div class="who-iam-wide">
                    <span class="text-xs text-faint-foreground">
                      {item.enabled ? "Not written yet" : "Paused"}
                    </span>
                  </div>
                  <div class="who-iam-narrow">
                    <Tag tone="neutral">{item.enabled ? "Unwritten" : "Paused"}</Tag>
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
                    leadingIcon="persist"
                    iconSize={12.5}
                    loading={writing}
                    disabled={busy}
                    aria-label="Write Now {item.path}"
                    title="Write touch file now"
                    onclick={() => handleWriteNow(item)}
                  >
                    Write
                  </Button>

                  <Button
                    variant="ghost"
                    size="xs"
                    disabled={busy}
                    aria-label="Preview JSON for {item.path}"
                    title="Preview JSON payload"
                    onclick={() => (previewItem = item)}
                  >
                    <Icon name="file" size={12.5} />
                    JSON
                  </Button>

                  <Button
                    variant="ghost"
                    size="xs"
                    disabled={busy || writing}
                    aria-label="Edit {item.path}"
                    onclick={() => openEdit(item)}
                  >
                    <Icon name="edit" size={12.5} />
                    Edit
                  </Button>

                  <Button
                    variant="danger-ghost"
                    size="xs"
                    icon
                    disabled={busy || writing}
                    aria-label="Delete {item.path}"
                    title="Delete {item.path}"
                    onclick={() => handleDelete(item)}
                  >
                    <Icon name="trash" size={13.5} />
                  </Button>
                </div>

                <div class="who-actions-compact">
                  <ActionMenu
                    label="Actions for {item.path}"
                    disabled={busy}
                    items={buildCompactMenu(item, busy, writing)}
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

<TouchDrawer
  item={selectedTouch}
  busy={selectedTouch ? busyId === selectedTouch.id : false}
  writing={selectedTouch ? writingId === selectedTouch.id : false}
  onclose={() => (selectedId = null)}
  ontoggle={handleToggle}
  onwrite={handleWriteNow}
  onedit={openEdit}
  ondelete={handleDelete}
/>

<TouchModal
  bind:open={modalOpen}
  mode={modalMode}
  touchItem={modalItem}
  {existingRecords}
/>

{#if previewItem}
  <Dialog
    open={true}
    size="md"
    title="Live TouchRecord Preview"
    description="Exact flattened JSON payload written to {previewItem.path} (ip is always an array, never null)."
    onclose={() => (previewItem = null)}
  >
    <div class="flex flex-col gap-3">
      <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground tabular-nums">
        <div class="flex items-center gap-2">
          <Tag tone="outline" class="font-mono">{previewItem.iam}</Tag>
          <span>
            {previewItem.preview?.ip?.length ?? 0} resolved {(previewItem.preview?.ip?.length ?? 0) === 1 ? "IP" : "IPs"}
          </span>
        </div>
        <span>
          {#if previewItem.preview?.last_update > 0}
            last_update: {formatDateTime(previewItem.preview.last_update)}
          {:else}
            last_update: 0 (unset)
          {/if}
        </span>
      </div>

      <div class="relative overflow-hidden rounded-xl border border-border bg-sidebar">
        <div class="flex items-center justify-between border-b border-border px-3 py-1.5">
          <code class="truncate font-mono text-[11.5px] text-muted-foreground">
            {previewItem.path}
          </code>
          <Button variant="ghost" size="xs" onclick={copyPreviewJson}>
            <Icon name={previewCopied ? "check" : "copy"} size={12.5} />
            {previewCopied ? "Copied" : "Copy JSON"}
          </Button>
        </div>
        <pre class="max-h-72 overflow-auto p-3.5 font-mono text-xs leading-relaxed tabular-nums text-foreground">{formattedPreviewJson}</pre>
      </div>
    </div>

    {#snippet footer()}
      <Button
        variant="secondary"
        leadingIcon="persist"
        iconSize={13.5}
        loading={writingId === previewItem.id}
        onclick={() => handleWriteNow(previewItem)}
      >
        Write Now
      </Button>
      <Button variant="primary" onclick={() => (previewItem = null)}>
        Done
      </Button>
    {/snippet}
  </Dialog>
{/if}
