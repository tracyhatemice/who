<script>
import { untrack } from "svelte";
import Button from "../components/Button.svelte";
import Empty from "../components/Empty.svelte";
import FilterBar from "../components/FilterBar.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Pagination from "../components/Pagination.svelte";
import Tag from "../components/Tag.svelte";
import TimeRangePicker from "../components/TimeRangePicker.svelte";
import TopBreakdown from "../components/TopBreakdown.svelte";
import { listIPHistory } from "../lib/api.js";
import { addUniqueChip } from "../lib/filterQuery.js";
import { formatDateTime, formatRelative } from "../lib/format.js";
import { app, openRecordDrawer } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

const VALID_RANGES = new Set(["1h", "24h", "7d", "30d", "all"]);

const FILTER_SCHEMA = [
  { key: "iam", label: "IAM", description: "Record or alias name" },
  {
    key: "source",
    label: "Source",
    description: "How the IP transition occurred",
    options: [
      { value: "iam", label: "iam", description: "Public /iam/{name} update" },
      { value: "admin", label: "admin", description: "Admin UI or API edit" },
      { value: "sync", label: "sync", description: "Manual sync dispatch" },
      { value: "import", label: "import", description: "Backup import" },
    ],
  },
  { key: "ip", label: "IP", description: "Old, new, or client IP" },
  {
    key: "delivery",
    label: "Delivery",
    description: "Side-effect delivery outcome",
    options: [
      { value: "ok", label: "ok", description: "All deliveries succeeded" },
      { value: "error", label: "error", description: "One or more failed" },
      { value: "none", label: "none", description: "No deliveries triggered" },
    ],
  },
];

const HISTORY_TOP_GROUPS = [
  { key: "iams", title: "Top IAMs" },
  { key: "sources", title: "Top Sources" },
  { key: "newIps", title: "Top New IPs" },
  { key: "clientIps", title: "Top Client IPs" },
];

let range = $state("all");
let customRange = $state(null);
let filterChips = $state([]);
let filterText = $state("");
let committedText = $state("");
let viewMode = $state("list");
let page = $state(1);
let pageSize = $state(50);

let items = $state([]);
let total = $state(0);
let topData = $state(null);
let facets = $state({});
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");

let debounceTimer = null;
let lastChipSig = "";
let lastRouteQuery = null;
let reqSeq = 0;
let suppressedQuerySig = "";

$effect(() => () => clearTimeout(debounceTimer));

function chipsSig(list) {
  return (list ?? []).map((c) => `${c?.key ?? ""}\0${c?.value ?? ""}`).join("\n");
}

function applyRouteQuery(query = {}) {
  clearTimeout(debounceTimer);
  filterText = "";
  committedText = "";
  customRange = null;
  range = VALID_RANGES.has(query.range) ? query.range : "all";

  let nextChips = [];
  for (const key of ["iam", "source", "ip", "delivery"]) {
    if (query[key]) {
      nextChips = addUniqueChip(nextChips, key, query[key]);
    }
  }
  lastChipSig = chipsSig(nextChips);
  filterChips = nextChips;
  page = 1;
}

$effect(() => {
  if (app.route.view !== "history") return;
  const qStr = app.route.queryString ?? "";
  if (qStr === lastRouteQuery) return;
  const isInitialMount = lastRouteQuery === null;
  lastRouteQuery = qStr;
  if (qStr === "") {
    if (!isInitialMount) {
      untrack(() => resetAllFilters());
    }
    return;
  }
  const query = untrack(() => app.route.query ?? {});
  untrack(() => applyRouteQuery(query));
});

function buildParams(targetPage = page) {
  const params = {
    page: targetPage,
    pageSize,
    view: viewMode,
    facets: "1",
  };
  if (customRange?.fromMs > 0 && customRange?.toMs > customRange.fromMs) {
    params.from = customRange.fromMs;
    params.to = customRange.toMs;
  } else {
    params.range = range;
  }

  const byKey = new Map();
  for (const chip of filterChips) {
    const k = String(chip?.key ?? "").toLowerCase();
    const v = String(chip?.value ?? "").trim();
    if (!k || !v) continue;
    if (!byKey.has(k)) byKey.set(k, []);
    byKey.get(k).push(v);
  }
  for (const key of ["iam", "source", "ip", "delivery"]) {
    const vals = byKey.get(key);
    if (vals?.length) params[key] = vals;
  }

  if (committedText) {
    params.q = committedText;
  }
  return params;
}

function querySignature(dataVersion, params) {
  return JSON.stringify([dataVersion, params]);
}

async function load(isManual = false, params = buildParams()) {
  const seq = ++reqSeq;
  const targetView = params.view;
  if (isManual) refreshing = true;
  else loading = true;

  try {
    const res = await listIPHistory(params);
    if (seq !== reqSeq) return;

    facets = res?.facets ?? {};
    total = Number(res?.total ?? 0);

    const serverPage = Math.max(1, Number(res?.page ?? 1) || 1);
    if (serverPage !== untrack(() => page)) {
      suppressedQuerySig = querySignature(
        untrack(() => app.dataVersion),
        { ...params, page: serverPage },
      );
      page = serverPage;
    }

    if (targetView === "top") {
      topData = res?.top ?? { total, groups: {} };
      items = [];
    } else {
      items = res?.items ?? [];
      topData = null;
    }
    loadError = "";
  } catch (err) {
    if (seq !== reqSeq) return;
    loadError = err?.message || "Failed to load IP history.";
    if (isManual || items.length > 0 || (targetView === "top" && topData)) {
      toast.error("Failed to load IP history", loadError);
    }
  } finally {
    if (seq === reqSeq) {
      loading = false;
      refreshing = false;
    }
  }
}

$effect(() => {
  const dv = app.dataVersion;
  const params = buildParams();
  const sig = querySignature(dv, params);
  if (sig === suppressedQuerySig) {
    suppressedQuerySig = "";
    return;
  }
  suppressedQuerySig = "";
  untrack(() => load(false, params));
});

function handleFilterChange({ chips, text }) {
  const nextChipSig = chipsSig(chips);
  const chipsChanged = nextChipSig !== lastChipSig;
  lastChipSig = nextChipSig;
  const cleanText = String(text ?? "").trim();

  if (chipsChanged || cleanText === "") {
    clearTimeout(debounceTimer);
    page = 1;
    committedText = cleanText;
  } else if (cleanText !== committedText) {
    clearTimeout(debounceTimer);
    debounceTimer = setTimeout(() => {
      page = 1;
      committedText = cleanText;
    }, 220);
  }
}

function handleTimeRangeChange() {
  page = 1;
}

function handleTopSelect({ key, value }) {
  const next = addUniqueChip(filterChips, key, value);
  if (next !== filterChips) {
    clearTimeout(debounceTimer);
    lastChipSig = chipsSig(next);
    committedText = filterText.trim();
    filterChips = next;
    page = 1;
  }
}

function setViewMode(nextMode) {
  if (viewMode === nextMode) return;
  viewMode = nextMode;
}

function resetAllFilters() {
  clearTimeout(debounceTimer);
  lastChipSig = "";
  filterChips = [];
  filterText = "";
  committedText = "";
  customRange = null;
  range = "all";
  page = 1;
}

function sourceTone(src) {
  if (src === "admin") return "brand";
  if (src === "sync") return "warning";
  if (src === "import") return "neutral";
  return "outline";
}

function handleRowKeydown(e, row) {
  if (e.target !== e.currentTarget) return;
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    openRecordDrawer(row.iam);
  }
}

const hasActiveFilter = $derived(
  filterChips.length > 0 ||
    Boolean(committedText) ||
    Boolean(customRange) ||
    range !== "all",
);

const topSections = $derived(
  HISTORY_TOP_GROUPS.map((g) => ({
    key: g.key,
    title: g.title,
    items: topData?.groups?.[g.key] ?? [],
  })),
);
</script>

<PageHeader
  title="IP History"
  description="Global timeline of IP transitions across all records and aliases."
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
    <TimeRangePicker
      bind:range
      bind:customRange
      defaultRange="all"
      onchange={handleTimeRangeChange}
    />
  {/snippet}

  <search class="flex w-full flex-wrap items-start gap-2.5">
    <div class="min-w-[15rem] flex-1">
      <FilterBar
        schema={FILTER_SCHEMA}
        bind:chips={filterChips}
        bind:text={filterText}
        {facets}
        label="Filter IP history"
        placeholder="Filter IP history (iam: source: ip: delivery:) or search…"
        onchange={handleFilterChange}
      />
    </div>

    <div
      role="group"
      aria-label="View mode"
      class="inline-flex h-9 shrink-0 items-center gap-0.5 rounded-lg border border-border bg-sidebar p-0.5"
    >
      <button
        type="button"
        aria-pressed={viewMode === "list"}
        onclick={() => setViewMode("list")}
        class="inline-flex h-7.5 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/60 motion-reduce:transition-none {viewMode === 'list'
          ? 'bg-background text-foreground shadow-2xs ring-1 ring-inset ring-border'
          : 'text-muted-foreground hover:text-foreground'}"
      >
        <Icon name="list" size={13.5} />
        <span>List</span>
      </button>
      <button
        type="button"
        aria-pressed={viewMode === "top"}
        onclick={() => setViewMode("top")}
        class="inline-flex h-7.5 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/60 motion-reduce:transition-none {viewMode === 'top'
          ? 'bg-background text-foreground shadow-2xs ring-1 ring-inset ring-border'
          : 'text-muted-foreground hover:text-foreground'}"
      >
        <Icon name="bar-chart" size={13.5} />
        <span>Top</span>
      </button>
    </div>
  </search>
</PageHeader>

<div class="flex flex-col gap-4 px-4 pt-4 pb-8 md:px-6">
  {#if viewMode === "top"}
    {#if loadError && !topData}
      <div class="rounded-xl border border-border bg-card shadow-panel">
        <Empty icon="alert" title="Couldn't load IP history">
          {loadError}
          {#snippet action()}
            <Button onclick={() => load(true)}>Retry</Button>
          {/snippet}
        </Empty>
      </div>
    {:else}
      <div class="transition-opacity motion-reduce:transition-none {loading && topData ? 'opacity-65' : ''}">
        <TopBreakdown
          sections={topSections}
          total={topData?.total ?? total}
          {loading}
          onselect={handleTopSelect}
        />
      </div>
    {/if}
  {:else if loading && items.length === 0}
    <div class="rounded-xl border border-border bg-card p-6 shadow-panel" aria-busy="true">
      <div class="flex flex-col gap-3">
        {#each [1, 2, 3, 4] as idx (idx)}
          <div class="h-11 rounded-lg bg-muted"></div>
        {/each}
      </div>
    </div>
  {:else if loadError && items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="alert" title="Couldn't load IP history">
        {loadError}
        {#snippet action()}
          <Button onclick={() => load(true)}>Retry</Button>
        {/snippet}
      </Empty>
    </div>
  {:else if items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty
        icon={hasActiveFilter ? "search" : "history"}
        title={hasActiveFilter ? "No matching IP transitions" : "No IP transitions recorded yet"}
      >
        {#if hasActiveFilter}
          No IP transitions matched your selected time window or filters.
        {:else}
          Changes from <code class="font-mono text-xs">/iam/&#123;name&#125;</code>, admin edits, manual syncs, and backup imports are recorded here automatically.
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
      aria-label="IP history entries"
      class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none transition-opacity focus-visible:ring-2 focus-visible:ring-ring/60 motion-reduce:transition-none {loading
        ? 'opacity-65'
        : ''}"
    >
      <table class="who-resp-table w-full text-left text-sm">
        <caption class="sr-only">IP history entries</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">IAM</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Transition</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Source</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Deliveries</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Client IP</th>
            <th scope="col" class="px-4 py-2.5 text-right font-medium">Timestamp</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-border">
          {#each items as row (row.id)}
            {@const errCount = (row.deliveries ?? []).filter((d) => d.status === "error").length}
            {@const okCount = (row.deliveries ?? []).filter((d) => d.status === "ok").length}
            <tr
              tabindex="0"
              aria-label="Inspect record {row.iam} transition at {formatDateTime(row.createdAt)}"
              onclick={() => openRecordDrawer(row.iam)}
              onkeydown={(e) => handleRowKeydown(e, row)}
              class="cursor-pointer transition-colors hover:bg-muted/45 focus-visible:bg-muted/55 focus-visible:outline-none"
            >
              <th scope="row" class="px-4 py-3 font-normal whitespace-nowrap">
                <code class="font-mono text-xs font-semibold text-foreground">
                  {row.iam}
                </code>
              </th>

              <td data-col="Transition" class="px-3 py-3">
                <div class="who-transition inline-flex min-w-0 flex-wrap items-center gap-1.5 font-mono text-xs tabular-nums">
                  <span class="rounded bg-muted px-1.5 py-0.5 break-all text-muted-foreground">
                    {row.oldIp || "unset"}
                  </span>
                  <Icon name="arrow-right" size={12} class="shrink-0 text-faint-foreground" />
                  <span class="rounded bg-sidebar px-1.5 py-0.5 font-semibold break-all text-foreground ring-1 ring-inset ring-border">
                    {row.newIp || "cleared"}
                  </span>
                </div>
              </td>

              <td data-col="Source" class="px-3 py-3 whitespace-nowrap">
                <Tag tone={sourceTone(row.source)}>{row.source || "iam"}</Tag>
              </td>

              <td data-col="Deliveries" class="px-3 py-3 whitespace-nowrap">
                {#if errCount > 0 || okCount > 0}
                  <div class="inline-flex flex-wrap items-center justify-end gap-1">
                    {#if errCount > 0}
                      <Tag tone="danger" dot class="tabular-nums">{errCount} failed</Tag>
                    {/if}
                    {#if okCount > 0}
                      <Tag tone="success" class="tabular-nums">{okCount} delivered</Tag>
                    {/if}
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">—</span>
                {/if}
              </td>

              <td data-col="Client IP" class="px-3 py-3 whitespace-nowrap">
                {#if row.clientIp}
                  <code class="font-mono text-xs tabular-nums text-muted-foreground">
                    {row.clientIp}
                  </code>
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

    <Pagination
      {total}
      {page}
      {pageSize}
      onpagechange={(nextPage) => (page = nextPage)}
      onpagesizechange={(nextSize) => {
        pageSize = nextSize;
        page = 1;
      }}
    />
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

    .who-transition {
      justify-content: flex-end;
    }
  }
</style>
