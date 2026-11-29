<script>
import Button from "../components/Button.svelte";
import Empty from "../components/Empty.svelte";
import Histogram from "../components/Histogram.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Tag from "../components/Tag.svelte";
import { listAccessLogs } from "../lib/api.js";
import {
  formatDateTime,
  formatDurationUs,
  formatRelative,
} from "../lib/format.js";
import { app } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";
import AccessDrawer from "./AccessDrawer.svelte";

const RANGES = [
  { id: "1h", label: "1h" },
  { id: "24h", label: "24h" },
  { id: "7d", label: "7d" },
  { id: "30d", label: "30d" },
  { id: "all", label: "all" },
];

const FILTER_PILLS = [
  { id: "all", label: "All" },
  { id: "iam", label: "/iam" },
  { id: "whois", label: "/whois" },
  { id: "whoami", label: "/whoami" },
  { id: "whoami_headers", label: "/whoami/headers" },
  { id: "changed", label: "IP Changed" },
  { id: "errors", label: "4xx/5xx" },
];

const BUCKETS_BY_RANGE = {
  "1h": 24,
  "24h": 24,
  "7d": 28,
  "30d": 30,
  all: 30,
};

let range = $state("24h");
let slice = $state(null);
let pill = $state("all");
let searchDraft = $state("");
let committedQuery = $state("");

let items = $state([]);
let histogram = $state([]);
let nextCursor = $state(0);
let loading = $state(true);
let refreshing = $state(false);
let loadingMore = $state(false);
let loadError = $state("");

let selectedEntry = $state(null);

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

function buildParams(cursorVal = 0) {
  const params = {
    limit: 60,
    buckets: BUCKETS_BY_RANGE[range] ?? 24,
  };
  if (slice) {
    params.from = slice.fromMs;
    params.to = slice.toMs;
  } else {
    params.range = range;
  }

  if (pill === "iam" || pill === "whois" || pill === "whoami" || pill === "whoami_headers") {
    params.kind = pill;
  } else if (pill === "changed") {
    params.changed = "1";
  } else if (pill === "errors") {
    params.errors = "1";
  }

  if (committedQuery) {
    params.q = committedQuery;
  }
  if (cursorVal > 0) {
    params.cursor = cursorVal;
  }
  return params;
}

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else loading = true;

  try {
    const res = await listAccessLogs(buildParams(0));
    if (seq !== reqSeq) return;
    items = res?.items ?? [];
    histogram = res?.histogram ?? [];
    nextCursor = res?.nextCursor ?? 0;
    loadError = "";
  } catch (err) {
    if (seq !== reqSeq) return;
    loadError = err?.message || "Failed to load access logs.";
    if (isManual) toast.error("Failed to refresh access log", loadError);
  } finally {
    if (seq === reqSeq) {
      loading = false;
      refreshing = false;
    }
  }
}

$effect(() => {
  app.dataVersion;
  range;
  slice;
  pill;
  committedQuery;
  load(false);
});

async function loadMore() {
  if (!nextCursor || loadingMore) return;
  const seq = reqSeq;
  loadingMore = true;
  try {
    const res = await listAccessLogs(buildParams(nextCursor));
    if (seq !== reqSeq) return;
    items = [...items, ...(res?.items ?? [])];
    nextCursor = res?.nextCursor ?? 0;
  } catch (err) {
    toast.error("Couldn't load older access logs", err?.message);
  } finally {
    if (seq === reqSeq) loadingMore = false;
  }
}

function selectRange(nextRange) {
  slice = null;
  range = nextRange;
}

function resetAllFilters() {
  clearSearch();
  pill = "all";
  slice = null;
  range = "24h";
}

function statusTone(code) {
  if (code >= 500) return "danger";
  if (code >= 400) return "warning";
  return "success";
}

function parseResultIps(raw) {
  if (!raw) return [];
  return String(raw)
    .split(/[\r\n,]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

const activeHistogramKind = $derived(
  pill === "iam"
    ? "iam"
    : pill === "whois"
      ? "whois"
      : pill === "whoami" || pill === "whoami_headers"
        ? "whoami"
        : null,
);

const hasActiveFilter = $derived(
  pill !== "all" || Boolean(committedQuery) || Boolean(slice),
);

function handleRowKeydown(e, row) {
  if (e.target !== e.currentTarget) return;
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    selectedEntry = row;
  }
}
</script>

<PageHeader
  title="Access Log"
  description="Searchable HTTP request log across /whoami, /iam, and /whois endpoints."
>
  {#snippet actions()}
    <div
      role="group"
      aria-label="Time range"
      class="flex items-center gap-0.5 rounded-lg border border-border bg-card p-0.5"
    >
      {#each RANGES as r (r.id)}
        <button
          type="button"
          aria-pressed={!slice && range === r.id}
          onclick={() => selectRange(r.id)}
          class="h-7 rounded-md px-2 text-xs font-medium tabular-nums transition-colors {!slice && range === r.id
            ? 'bg-sidebar text-foreground ring-1 ring-inset ring-border'
            : 'text-muted-foreground hover:text-foreground'}"
        >
          {r.label}
        </button>
      {/each}
    </div>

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

  <search class="flex w-full flex-col gap-2.5">
    <div class="flex w-full flex-wrap items-center justify-between gap-2.5">
      <!-- Search by IAM or IP -->
      <div class="relative min-w-[15rem] flex-1 sm:max-w-xs">
        <label for="access-log-search" class="sr-only">
          Search access log by IAM name, IP address, or path
        </label>
        <Icon
          name="search"
          size={14}
          class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-faint-foreground"
        />
        <input
          id="access-log-search"
          data-search-input
          type="search"
          autocomplete="off"
          autocorrect="off"
          autocapitalize="none"
          spellcheck="false"
          placeholder="Search IAM, client/result IP, or path…"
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

      <!-- Filter Pills (role="group" + aria-pressed) -->
      <div
        role="group"
        aria-label="Endpoint and status filters"
        class="flex flex-wrap items-center gap-1 rounded-lg border border-border bg-sidebar p-0.5"
      >
        {#each FILTER_PILLS as p (p.id)}
          <button
            type="button"
            aria-pressed={pill === p.id}
            onclick={() => (pill = p.id)}
            class="inline-flex h-7 items-center rounded-md px-2.5 text-xs font-medium transition-colors {pill === p.id
              ? 'bg-background text-foreground shadow-2xs ring-1 ring-inset ring-border'
              : 'text-muted-foreground hover:text-foreground'}"
          >
            <span class={p.label.startsWith("/") ? "font-mono" : ""}>
              {p.label}
            </span>
          </button>
        {/each}
      </div>
    </div>
  </search>
</PageHeader>

<div class="flex flex-col gap-4 px-4 pt-4 pb-8 md:px-6">
  <!-- Stacked Traffic Histogram -->
  <Histogram
    buckets={histogram}
    {range}
    {slice}
    activeKind={activeHistogramKind}
    onpick={(fromMs, toMs) => (slice = { fromMs, toMs })}
    onclear={() => (slice = null)}
  />

  <!-- Request Log Table -->
  {#if loading && items.length === 0}
    <div class="rounded-xl border border-border bg-card p-6 shadow-panel" aria-busy="true">
      <div class="flex flex-col gap-3">
        {#each [1, 2, 3, 4, 5] as idx (idx)}
          <div class="h-10 rounded-lg bg-muted"></div>
        {/each}
      </div>
    </div>
  {:else if loadError && items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="alert" title="Couldn't load access log">
        {loadError}
        {#snippet action()}
          <Button onclick={() => load(true)}>Retry</Button>
        {/snippet}
      </Empty>
    </div>
  {:else if items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty
        icon={hasActiveFilter ? "search" : "activity"}
        title={hasActiveFilter ? "No matching requests" : "No HTTP requests recorded"}
      >
        {#if hasActiveFilter}
          No requests matched your selected time window, filter pill, or search query.
        {:else}
          Requests to <code class="font-mono text-xs">/whoami</code>, <code class="font-mono text-xs">/iam/&#123;name&#125;</code>, and <code class="font-mono text-xs">/whois/&#123;name&#125;</code> will stream into this log automatically.
        {/if}
        {#snippet action()}
          {#if hasActiveFilter}
            <Button onclick={resetAllFilters}>Reset filters</Button>
          {/if}
        {/snippet}
      </Empty>
    </div>
  {:else}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div
      tabindex="0"
      role="region"
      aria-label="HTTP access log entries"
      class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
    >
      <table class="who-resp-table w-full text-left text-sm">
        <caption class="sr-only">HTTP access log entries</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">Endpoint</th>
            <th scope="col" class="px-3 py-2.5 font-medium">IAM</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Client IP</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Result IP</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Status</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Latency</th>
            <th scope="col" class="px-4 py-2.5 text-right font-medium">Time</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-border">
          {#each items as row (row.id)}
            {@const parsedResults = parseResultIps(row.resultIp)}
            {@const firstResultIp = parsedResults[0] ?? ""}
            {@const extraResultCount = Math.max(0, parsedResults.length - 1)}
            <tr
              tabindex="0"
              aria-label="Inspect request {row.method} {row.path} at {formatDateTime(row.createdAt)}"
              onclick={() => (selectedEntry = row)}
              onkeydown={(e) => handleRowKeydown(e, row)}
              class="cursor-pointer transition-colors hover:bg-muted/45 focus-visible:bg-muted/55 focus-visible:outline-none"
            >
              <th scope="row" class="max-w-xs px-4 py-2.5 font-normal">
                <div class="flex flex-wrap items-center gap-1.5">
                  <span class="font-mono text-[11px] font-semibold text-muted-foreground">
                    {row.method}
                  </span>
                  <code class="truncate font-mono text-xs font-medium text-foreground">
                    {row.path}
                  </code>
                  {#if row.changed}
                    <Tag tone="brand" dot>IP Changed</Tag>
                  {/if}
                </div>
              </th>

              <td data-col="IAM" class="px-3 py-2.5 whitespace-nowrap">
                {#if row.iam}
                  <code class="font-mono text-xs text-foreground">{row.iam}</code>
                {:else}
                  <span class="text-xs text-faint-foreground">—</span>
                {/if}
              </td>

              <td data-col="Client IP" class="px-3 py-2.5 whitespace-nowrap">
                <code class="font-mono text-xs tabular-nums text-muted-foreground">
                  {row.clientIp || "—"}
                </code>
              </td>

              <td data-col="Result IP" class="px-3 py-2.5 whitespace-nowrap">
                {#if firstResultIp}
                  <div class="inline-flex items-center gap-1">
                    <code class="font-mono text-xs tabular-nums text-foreground">
                      {firstResultIp}
                    </code>
                    {#if extraResultCount > 0}
                      <Tag tone="outline" class="tabular-nums">
                        +{extraResultCount}
                      </Tag>
                    {/if}
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">—</span>
                {/if}
              </td>

              <td data-col="Status" class="px-3 py-2.5 whitespace-nowrap">
                <Tag tone={statusTone(row.statusCode)} class="font-mono tabular-nums">
                  {row.statusCode}
                </Tag>
              </td>

              <td data-col="Latency" class="px-3 py-2.5 whitespace-nowrap">
                <span class="font-mono text-xs tabular-nums text-muted-foreground">
                  {formatDurationUs(row.durationUs)}
                </span>
              </td>

              <td
                data-col="Time"
                class="px-4 py-2.5 text-right whitespace-nowrap tabular-nums"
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

<AccessDrawer
  entry={selectedEntry}
  onclose={() => (selectedEntry = null)}
/>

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
