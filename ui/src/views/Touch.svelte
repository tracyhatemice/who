<script>
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Dialog from "../components/Dialog.svelte";
import Empty from "../components/Empty.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Switch from "../components/Switch.svelte";
import Tag from "../components/Tag.svelte";
import {
  deleteTouch,
  listRecords,
  listTouch,
  updateTouch,
  writeTouchNow,
} from "../lib/api.js";
import {
  deliveryStatusLabel,
  formatDateTime,
  formatDurationMs,
  formatNumber,
  formatRelative,
} from "../lib/format.js";
import {
  app,
  bumpDataVersion,
  openRecordDrawer,
} from "../lib/state.svelte.js";
import { confirmDialog, toast } from "../lib/toast.svelte.js";
import TouchModal from "./TouchModal.svelte";

let items = $state([]);
let existingRecords = $state([]);
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");
let query = $state("");
let filter = $state("all");

let busyId = $state(null);
let writingId = $state(null);

let modalOpen = $state(false);
let modalMode = $state("create");
let modalItem = $state(null);

let previewItem = $state(null);
let previewCopied = $state(false);

let reqSeq = 0;

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else if (!items.length) loading = true;

  try {
    const [touchRes, recRes] = await Promise.all([listTouch(), listRecords()]);
    if (seq !== reqSeq) return;
    items = touchRes?.items ?? [];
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
  load(false);
});

const FILTER_PILLS = $derived([
  { id: "all", label: "All", count: items.length },
  { id: "enabled", label: "Enabled", count: items.filter((t) => t.enabled).length },
  { id: "disabled", label: "Disabled", count: items.filter((t) => !t.enabled).length },
  {
    id: "errors",
    label: "Write Errors",
    count: items.filter((t) => t.lastDelivery?.status === "error").length,
  },
]);

const filteredItems = $derived.by(() => {
  const q = query.trim().toLowerCase();
  return items.filter((t) => {
    if (filter === "enabled" && !t.enabled) return false;
    if (filter === "disabled" && t.enabled) return false;
    if (filter === "errors" && t.lastDelivery?.status !== "error") return false;
    if (!q) return true;
    return (
      t.iam.toLowerCase().includes(q) ||
      t.path.toLowerCase().includes(q) ||
      (t.preview?.ip ?? []).some((ip) => ip.toLowerCase().includes(q))
    );
  });
});

const formattedPreviewJson = $derived(
  previewItem?.preview
    ? JSON.stringify(previewItem.preview, null, 2)
    : "",
);

async function copyPreviewJson() {
  if (!formattedPreviewJson) return;
  try {
    await navigator.clipboard.writeText(formattedPreviewJson);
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
    toast.success("Deleted touch file rule", item.path);
    bumpDataVersion();
  } catch (err) {
    toast.error("Failed to delete touch file rule", err?.message);
  } finally {
    busyId = null;
  }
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
      loading={refreshing}
      onclick={() => load(true)}
    >
      <Icon name="refresh" size={14} />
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

  <search class="flex w-full flex-wrap items-center justify-between gap-2.5">
    <div class="relative min-w-[15rem] flex-1 sm:max-w-xs">
      <label for="touch-search" class="sr-only">Search touch files</label>
      <Icon
        name="search"
        size={14}
        class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-faint-foreground"
      />
      <input
        id="touch-search"
        data-search-input
        type="search"
        autocomplete="off"
        autocorrect="off"
        autocapitalize="none"
        spellcheck="false"
        placeholder="Search IAM, path, or IP…"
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
    </div>

    <div
      role="group"
      aria-label="Filter touch files"
      class="flex flex-wrap items-center gap-1 rounded-lg border border-border bg-sidebar p-0.5"
    >
      {#each FILTER_PILLS as pill (pill.id)}
        <button
          type="button"
          aria-pressed={filter === pill.id}
          onclick={() => (filter = pill.id)}
          class="inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium transition-colors {filter === pill.id
            ? 'bg-background text-foreground shadow-2xs ring-1 ring-inset ring-border'
            : 'text-muted-foreground hover:text-foreground'}"
        >
          <span>{pill.label}</span>
          <span class="tabular-nums text-[11px] text-faint-foreground">
            {formatNumber(pill.count)}
          </span>
        </button>
      {/each}
    </div>
  </search>
</PageHeader>

<div class="px-4 pt-4 pb-8 md:px-6">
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
          <Button
            onclick={() => {
              query = "";
              filter = "all";
            }}
          >
            Reset filters
          </Button>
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
      <table class="who-resp-table w-full text-left text-sm">
        <caption class="sr-only">Touch file rules</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">File Path</th>
            <th scope="col" class="px-3 py-2.5 font-medium">IAM</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Resolved IPs</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Enabled</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Last Write</th>
            <th scope="col" class="px-4 py-2.5 text-right font-medium">Actions</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-border">
          {#each filteredItems as item (item.id)}
            {@const busy = busyId === item.id}
            {@const writing = writingId === item.id}
            {@const resolvedCount = item.preview?.ip?.length ?? 0}
            <tr class="transition-colors hover:bg-muted/35">
              <th scope="row" class="max-w-md px-4 py-3 font-normal">
                <CopyText inline value={item.path} label="Copy file path" class="-ms-1.5" />
              </th>

              <td data-col="IAM" class="px-3 py-3 whitespace-nowrap">
                <button
                  type="button"
                  onclick={() => openRecordDrawer(item.iam)}
                  class="inline-flex items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-xs text-foreground transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60"
                >
                  {item.iam}
                </button>
              </td>

              <td data-col="Resolved IPs" class="px-3 py-3 whitespace-nowrap">
                {#if resolvedCount > 0}
                  <div class="flex flex-wrap items-center gap-1">
                    <code class="font-mono text-xs tabular-nums text-foreground">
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

              <td data-col="Enabled" class="px-3 py-3 whitespace-nowrap">
                <Switch
                  checked={item.enabled}
                  disabled={busy}
                  label="Touch file {item.path}"
                  onchange={(next) => handleToggle(item, next)}
                />
              </td>

              <td data-col="Last Write" class="px-3 py-3">
                {#if item.lastDelivery}
                  <div class="flex flex-col items-start gap-1">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <Tag
                        tone={item.lastDelivery.status === "ok" ? "success" : "danger"}
                        dot
                        class="tabular-nums"
                      >
                        {deliveryStatusLabel(item.lastDelivery)}
                      </Tag>
                      <span
                        class="text-xs tabular-nums text-muted-foreground"
                        title={formatDateTime(item.lastDelivery.createdAt)}
                      >
                        {formatRelative(item.lastDelivery.createdAt)}
                      </span>
                    </div>
                    {#if item.lastDelivery.error}
                      <span class="max-w-xs truncate font-mono text-[11px] text-error" title={item.lastDelivery.error}>
                        {item.lastDelivery.error}
                      </span>
                    {/if}
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">Not written yet</span>
                {/if}
              </td>

              <td data-col="Actions" class="px-4 py-3 text-right whitespace-nowrap">
                <div class="inline-flex flex-wrap items-center justify-end gap-1">
                  <Button
                    variant="secondary"
                    size="xs"
                    loading={writing}
                    disabled={busy}
                    aria-label="Write Now {item.path}"
                    onclick={() => handleWriteNow(item)}
                  >
                    <Icon name="persist" size={12.5} />
                    Write Now
                  </Button>

                  <Button
                    variant="ghost"
                    size="xs"
                    disabled={busy}
                    aria-label="Preview JSON for {item.path}"
                    onclick={() => (previewItem = item)}
                  >
                    <Icon name="file" size={12.5} />
                    Preview JSON
                  </Button>

                  <Button
                    variant="ghost"
                    size="xs"
                    disabled={busy || writing}
                    aria-label="Edit {item.path}"
                    onclick={() => {
                      modalMode = "edit";
                      modalItem = item;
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
                    disabled={busy || writing}
                    aria-label="Delete {item.path}"
                    title="Delete {item.path}"
                    onclick={() => handleDelete(item)}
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
        loading={writingId === previewItem.id}
        onclick={() => handleWriteNow(previewItem)}
      >
        <Icon name="persist" size={13.5} />
        Write Now
      </Button>
      <Button variant="primary" onclick={() => (previewItem = null)}>
        Done
      </Button>
    {/snippet}
  </Dialog>
{/if}

<style>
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
