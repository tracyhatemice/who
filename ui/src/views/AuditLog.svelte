<script>
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Empty from "../components/Empty.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Tag from "../components/Tag.svelte";
import { listAuditLogs } from "../lib/api.js";
import { formatDateTime, formatRelative } from "../lib/format.js";
import { app } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

// Maps exact UI pill labels from Task 10 brief to backend SQLite category values
const CATEGORIES = [
  { id: "", label: "All" },
  { id: "auth", label: "Auth" },
  { id: "record", label: "Records" },
  { id: "ddns", label: "DDNS" },
  { id: "secret", label: "Secrets" },
  { id: "webhook", label: "Webhooks" },
  { id: "touch", label: "Touch" },
  { id: "settings", label: "Settings" },
];

let category = $state("");
let searchDraft = $state("");
let committedQuery = $state("");

let items = $state([]);
let nextCursor = $state(0);
let loading = $state(true);
let refreshing = $state(false);
let loadingMore = $state(false);
let loadError = $state("");

let debounceTimer = null;
let reqSeq = 0;

function handleSearchInput() {
  clearTimeout(debounceTimer);
  debounceTimer = setTimeout(() => {
    committedQuery = searchDraft.trim();
  }, 220);
}

function clearSearch() {
  clearTimeout(debounceTimer);
  searchDraft = "";
  committedQuery = "";
}

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else loading = true;

  try {
    const res = await listAuditLogs({
      category: category || undefined,
      q: committedQuery || undefined,
      limit: 50,
    });
    if (seq !== reqSeq) return;
    items = res?.items ?? [];
    nextCursor = res?.nextCursor ?? 0;
    loadError = "";
  } catch (err) {
    if (seq !== reqSeq) return;
    loadError = err?.message || "Failed to load audit log.";
    if (isManual) toast.error("Failed to refresh audit log", loadError);
  } finally {
    if (seq === reqSeq) {
      loading = false;
      refreshing = false;
    }
  }
}

$effect(() => {
  app.dataVersion;
  category;
  committedQuery;
  load(false);
});

async function loadMore() {
  if (!nextCursor || loadingMore) return;
  const seq = reqSeq;
  loadingMore = true;
  try {
    const res = await listAuditLogs({
      category: category || undefined,
      q: committedQuery || undefined,
      limit: 50,
      cursor: nextCursor,
    });
    if (seq !== reqSeq) return;
    items = [...items, ...(res?.items ?? [])];
    nextCursor = res?.nextCursor ?? 0;
  } catch (err) {
    toast.error("Couldn't load older audit events", err?.message);
  } finally {
    if (seq === reqSeq) loadingMore = false;
  }
}

function categoryTone(cat) {
  if (cat === "auth") return "brand";
  if (cat === "record") return "success";
  if (cat === "secret") return "warning";
  if (cat === "ddns" || cat === "webhook" || cat === "touch") return "outline";
  if (cat === "settings") return "warning";
  return "neutral";
}

const hasActiveFilter = $derived(
  Boolean(category) || Boolean(committedQuery),
);
</script>

<PageHeader
  title="Audit Log"
  description="Administrative mutations, token rotations, backups, and OIDC sign-in events."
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
  {/snippet}

  <search class="flex w-full flex-wrap items-center justify-between gap-2.5">
    <div class="relative min-w-[15rem] flex-1 sm:max-w-xs">
      <label for="audit-log-search" class="sr-only">
        Search audit log by summary, action, actor email, or IP
      </label>
      <Icon
        name="search"
        size={14}
        class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-faint-foreground"
      />
      <input
        id="audit-log-search"
        data-search-input
        type="search"
        autocomplete="off"
        autocorrect="off"
        autocapitalize="none"
        spellcheck="false"
        placeholder="Search summary, actor, action, or IP…"
        bind:value={searchDraft}
        oninput={handleSearchInput}
        onkeydown={(e) => {
          if (e.key === "Enter" && !e.isComposing) {
            clearTimeout(debounceTimer);
            committedQuery = searchDraft.trim();
          }
        }}
        class="h-8.5 w-full rounded-lg border border-input bg-card pr-8 pl-8.5 text-sm text-foreground shadow-2xs outline-none placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
      />
      {#if searchDraft}
        <button
          type="button"
          aria-label="Clear search"
          onclick={clearSearch}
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
      aria-label="Audit category filter"
      class="flex flex-wrap items-center gap-1 rounded-lg border border-border bg-sidebar p-0.5"
    >
      {#each CATEGORIES as cat (cat.id)}
        <button
          type="button"
          aria-pressed={category === cat.id}
          onclick={() => (category = cat.id)}
          class="inline-flex h-7 items-center rounded-md px-2.5 text-xs font-medium transition-colors {category === cat.id
            ? 'bg-background text-foreground shadow-2xs ring-1 ring-inset ring-border'
            : 'text-muted-foreground hover:text-foreground'}"
        >
          {cat.label}
        </button>
      {/each}
    </div>
  </search>
</PageHeader>

<div class="flex flex-col gap-4 px-4 pt-4 pb-8 md:px-6">
  {#if loading && items.length === 0}
    <div class="rounded-xl border border-border bg-card p-6 shadow-panel" aria-busy="true">
      <div class="flex flex-col gap-3">
        {#each [1, 2, 3, 4] as idx (idx)}
          <div class="h-11 rounded-lg bg-muted"></div>
        {/each}
      </div>
    </div>
  {:else if loadError && items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="alert" title="Couldn't load audit log">
        {loadError}
        {#snippet action()}
          <Button onclick={() => load(true)}>Retry</Button>
        {/snippet}
      </Empty>
    </div>
  {:else if items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty
        icon={hasActiveFilter ? "search" : "shield"}
        title={hasActiveFilter ? "No matching audit events" : "No audit events yet"}
      >
        {#if hasActiveFilter}
          No administrative events matched your selected category or search query.
        {:else}
          OIDC sign-ins, record edits, token rotations, DDNS/webhook tests, and backup operations are logged here automatically.
        {/if}
        {#snippet action()}
          {#if hasActiveFilter}
            <Button
              onclick={() => {
                category = "";
                clearSearch();
              }}
            >
              Reset filters
            </Button>
          {/if}
        {/snippet}
      </Empty>
    </div>
  {:else}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div
      tabindex="0"
      role="region"
      aria-label="Audit log entries"
      class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
    >
      <table class="who-resp-table w-full text-left text-sm">
        <caption class="sr-only">Audit log entries</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">Summary</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Action</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Actor</th>
            <th scope="col" class="px-3 py-2.5 font-medium">IP</th>
            <th scope="col" class="px-4 py-2.5 text-right font-medium">Timestamp</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-border">
          {#each items as row (row.id)}
            <tr class="transition-colors hover:bg-muted/35">
              <th scope="row" class="max-w-md px-4 py-3 font-normal">
                <div class="flex flex-col gap-0.5">
                  <span class="text-sm font-medium text-foreground">
                    {row.summary}
                  </span>
                  {#if row.target}
                    <span class="truncate font-mono text-[11px] text-faint-foreground">
                      Target: {row.target}
                    </span>
                  {/if}
                </div>
              </th>

              <td data-col="Action" class="px-3 py-3 whitespace-nowrap">
                <div class="inline-flex items-center gap-1.5">
                  <Tag tone={categoryTone(row.category)}>
                    {row.category}
                  </Tag>
                  <code class="font-mono text-xs text-muted-foreground">
                    {row.action}
                  </code>
                </div>
              </td>

              <td data-col="Actor" class="px-3 py-3">
                <div class="flex flex-col gap-0.5">
                  <span class="text-xs font-medium text-foreground">
                    {row.actorEmail || row.actorSub || "system"}
                  </span>
                  {#if row.actorEmail && row.actorSub}
                    <span class="max-w-[12rem] truncate font-mono text-[10.5px] text-faint-foreground" title={row.actorSub}>
                      {row.actorSub}
                    </span>
                  {/if}
                </div>
              </td>

              <td data-col="IP" class="px-3 py-3 whitespace-nowrap">
                {#if row.ip}
                  <CopyText inline value={row.ip} label="Copy actor IP" class="-ms-1.5" />
                {:else}
                  <span class="text-xs text-faint-foreground">—</span>
                {/if}
              </td>

              <td
                data-col="Timestamp"
                class="px-4 py-3 text-right whitespace-nowrap tabular-nums"
                title={formatDateTime(row.createdAt)}
              >
                <div class="text-xs text-foreground">
                  {formatRelative(row.createdAt)}
                </div>
                <div class="font-mono text-[10.5px] text-faint-foreground">
                  {formatDateTime(row.createdAt)}
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>

    {#if nextCursor > 0}
      <div class="pt-1 text-center">
        <Button
          variant="secondary"
          size="sm"
          loading={loadingMore}
          onclick={loadMore}
        >
          Load more
        </Button>
      </div>
    {/if}
  {/if}
</div>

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
