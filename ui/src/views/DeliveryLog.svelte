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
import { listDeliveryLogs } from "../lib/api.js";
import { addUniqueChip } from "../lib/filterQuery.js";
import {
  deliveryKindLabel,
  deliveryOutcomeLabel,
  formatDateTime,
  formatDurationMs,
  formatRelative,
} from "../lib/format.js";
import { app } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";
import DeliveryDrawer, {
  deliveryKindIcon,
  deliveryTriggerLabel,
} from "./DeliveryDrawer.svelte";

const VALID_RANGES = new Set(["1h", "24h", "7d", "30d", "all"]);

const FILTER_SCHEMA = [
  { key: "iam", label: "IAM", description: "Target record or alias" },
  {
    key: "kind",
    label: "Kind",
    description: "Side-effect integration type",
    options: [
      { value: "ddns", label: "ddns", description: "Dynamic DNS update" },
      { value: "webhook", label: "webhook", description: "HTTP webhook dispatch" },
      { value: "touch", label: "touch", description: "Touch file write" },
    ],
  },
  {
    key: "status",
    label: "Status",
    description: "Delivery outcome",
    options: [
      { value: "ok", label: "ok", description: "Succeeded" },
      { value: "error", label: "error", description: "Failed" },
    ],
  },
  { key: "target", label: "Target", description: "Domain, URL, or file path" },
  {
    key: "trigger",
    label: "Trigger",
    description: "What initiated the delivery",
    options: [
      { value: "change", label: "change", description: "Linked to an IP change" },
      { value: "manual", label: "manual", description: "Standalone manual test or write" },
    ],
  },
];

const DELIVERY_TOP_GROUPS = [
  { key: "targets", title: "Top Targets" },
  { key: "iams", title: "Top IAMs" },
  { key: "kinds", title: "Top Kinds" },
  { key: "statuses", title: "Top Statuses" },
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

let selectedEntry = $state(null);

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
  for (const key of ["iam", "kind", "status", "target", "trigger"]) {
    if (query[key]) {
      nextChips = addUniqueChip(nextChips, key, query[key]);
    }
  }
  lastChipSig = chipsSig(nextChips);
  filterChips = nextChips;
  page = 1;
}

$effect(() => {
  if (app.route.view !== "deliveries") return;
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
  for (const key of ["iam", "kind", "status", "target", "trigger"]) {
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
    const res = await listDeliveryLogs(params);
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
    loadError = err?.message || "Failed to load delivery log.";
    if (isManual || items.length > 0 || (targetView === "top" && topData)) {
      toast.error("Failed to load delivery log", loadError);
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

function handleRowKeydown(e, row) {
  if (e.target !== e.currentTarget) return;
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    selectedEntry = row;
  }
}

const hasActiveFilter = $derived(
  filterChips.length > 0 ||
    Boolean(committedText) ||
    Boolean(customRange) ||
    range !== "all",
);

const topSections = $derived(
  DELIVERY_TOP_GROUPS.map((g) => ({
    key: g.key,
    title: g.title,
    items: topData?.groups?.[g.key] ?? [],
  })),
);
</script>

<PageHeader
  title="Delivery Log"
  description="DDNS, webhook, and touch-file delivery outcomes and diagnostics."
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
        label="Filter delivery log"
        placeholder="Filter delivery log (iam: kind: status: target: trigger:) or search…"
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
        <Empty icon="alert" title="Couldn't load delivery log">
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
        {#each [1, 2, 3, 4, 5] as idx (idx)}
          <div class="h-10 rounded-lg bg-muted"></div>
        {/each}
      </div>
    </div>
  {:else if loadError && items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="alert" title="Couldn't load delivery log">
        {loadError}
        {#snippet action()}
          <Button onclick={() => load(true)}>Retry</Button>
        {/snippet}
      </Empty>
    </div>
  {:else if items.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty
        icon={hasActiveFilter ? "search" : "bolt"}
        title={hasActiveFilter ? "No matching deliveries" : "No side-effect deliveries recorded"}
      >
        {#if hasActiveFilter}
          No deliveries matched your selected time window or filters.
        {:else}
          DDNS updates, webhook dispatches, and touch-file writes from IP changes or manual tests appear here automatically.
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
      aria-label="Delivery log entries"
      class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none transition-opacity focus-visible:ring-2 focus-visible:ring-ring/60 motion-reduce:transition-none {loading
        ? 'opacity-65'
        : ''}"
    >
      <table class="who-resp-table w-full text-left text-sm">
        <caption class="sr-only">Delivery log entries</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">IAM</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Kind</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Target</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Status</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Duration</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Trigger</th>
            <th scope="col" class="px-4 py-2.5 text-right font-medium">Timestamp</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-border">
          {#each items as row (row.id)}
            <tr
              tabindex="0"
              aria-label="Inspect {deliveryKindLabel(row.kind)} delivery for {row.iam} at {formatDateTime(row.createdAt)}"
              onclick={() => (selectedEntry = row)}
              onkeydown={(e) => handleRowKeydown(e, row)}
              class="cursor-pointer transition-colors hover:bg-muted/45 focus-visible:bg-muted/55 focus-visible:outline-none"
            >
              <th scope="row" class="px-4 py-3 font-normal whitespace-nowrap">
                <code class="font-mono text-xs font-semibold text-foreground">
                  {row.iam}
                </code>
              </th>

              <td data-col="Kind" class="px-3 py-3 whitespace-nowrap">
                <span class="inline-flex items-center gap-1.5">
                  <Icon name={deliveryKindIcon(row.kind)} size={13} class="text-muted-foreground" />
                  <Tag tone="neutral">{deliveryKindLabel(row.kind)}</Tag>
                </span>
              </td>

              <td data-col="Target" class="max-w-xs px-3 py-3">
                <div class="flex min-w-0 flex-col gap-0.5">
                  <code class="truncate font-mono text-xs text-foreground" title={row.target}>
                    {row.target || "—"}
                  </code>
                  {#if row.error}
                    <span class="truncate font-mono text-[11px] text-error" title={row.error}>
                      {row.error}
                    </span>
                  {/if}
                </div>
              </td>

              <td data-col="Status" class="px-3 py-3 whitespace-nowrap">
                <Tag
                  tone={row.status === "ok" ? "success" : "danger"}
                  dot
                  class="tabular-nums"
                >
                  {deliveryOutcomeLabel(row)}
                </Tag>
              </td>

              <td data-col="Duration" class="px-3 py-3 whitespace-nowrap">
                <span class="font-mono text-xs tabular-nums text-muted-foreground">
                  {formatDurationMs(row.durationMs)}
                </span>
              </td>

              <td data-col="Trigger" class="px-3 py-3 whitespace-nowrap">
                <Tag tone={row.historyId > 0 ? "outline" : "brand"}>
                  {deliveryTriggerLabel(row)}
                </Tag>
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

<DeliveryDrawer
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
      max-width: none;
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
