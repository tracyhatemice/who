<script>
import { untrack } from "svelte";
import Button from "../components/Button.svelte";
import Empty from "../components/Empty.svelte";
import FilterBar from "../components/FilterBar.svelte";
import Histogram from "../components/Histogram.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Pagination from "../components/Pagination.svelte";
import Tag from "../components/Tag.svelte";
import TimeRangePicker from "../components/TimeRangePicker.svelte";
import TopBreakdown from "../components/TopBreakdown.svelte";
import { listAccessLogs } from "../lib/api.js";
import { addUniqueChip } from "../lib/filterQuery.js";
import {
  formatDateTime,
  formatDurationUs,
  formatRelative,
} from "../lib/format.js";
import { app } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";
import AccessDrawer from "./AccessDrawer.svelte";

const FILTER_SCHEMA = [
  {
    key: "endpoint",
    label: "Endpoint",
    description: "Public endpoint or path",
    options: [
      { value: "iam", label: "/iam", description: "Register or update IP" },
      { value: "whois", label: "/whois", description: "Resolve name or alias" },
      { value: "whoami", label: "/whoami", description: "Detect client IP" },
      {
        value: "whoami_headers",
        label: "/whoami/headers",
        description: "Inspect request headers",
      },
    ],
  },
  { key: "iam", label: "IAM", description: "Target record or alias" },
  {
    key: "method",
    label: "Method",
    description: "HTTP method",
    options: ["GET", "HEAD"],
  },
  {
    key: "status",
    label: "Status",
    description: "HTTP status code or class",
    options: [
      { value: "2xx", label: "2xx", description: "Success responses" },
      { value: "4xx", label: "4xx", description: "Client errors" },
      { value: "5xx", label: "5xx", description: "Server errors" },
      { value: "errors", label: "errors", description: "All 4xx/5xx responses" },
    ],
  },
  { key: "ip", label: "IP", description: "Client or result IP" },
  {
    key: "changed",
    label: "Changed",
    description: "Whether IP changed",
    options: [
      { value: "true", label: "true", description: "IP changed on update" },
      { value: "false", label: "false", description: "IP unchanged" },
    ],
  },
  {
    key: "user-agent",
    label: "User-Agent",
    description: "HTTP User-Agent substring",
  },
];

const ACCESS_TOP_GROUPS = [
  { key: "endpoints", title: "Top Endpoints" },
  { key: "iams", title: "Top IAMs" },
  { key: "clientIps", title: "Top Client IPs" },
  { key: "statuses", title: "Top Status Codes" },
  { key: "userAgents", title: "Top User-Agents" },
];

const BUCKETS_BY_RANGE = {
  "1h": 24,
  "24h": 24,
  "7d": 28,
  "30d": 30,
  all: 30,
};

let range = $state("24h");
let customRange = $state(null);
let filterChips = $state([]);
let filterText = $state("");
let committedText = $state("");
let viewMode = $state("list");
let page = $state(1);
let pageSize = $state(50);

let items = $state([]);
let total = $state(0);
let histogram = $state([]);
let topData = $state(null);
let facets = $state({});
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");

let selectedEntry = $state(null);

let debounceTimer = null;
let lastChipSig = "";
let reqSeq = 0;
let suppressedQuerySig = "";

$effect(() => () => clearTimeout(debounceTimer));

function chipsSig(list) {
  return (list ?? []).map((c) => `${c?.key ?? ""}\0${c?.value ?? ""}`).join("\n");
}

function resolveBucketCount() {
  if (customRange?.fromMs > 0 && customRange?.toMs > customRange.fromMs) {
    const span = customRange.toMs - customRange.fromMs;
    if (span <= 2 * 86_400_000) return 24;
    if (span <= 10 * 86_400_000) return 28;
    return 30;
  }
  return BUCKETS_BY_RANGE[range] ?? 24;
}

function buildParams(targetPage = page) {
  const params = {
    page: targetPage,
    pageSize,
    buckets: resolveBucketCount(),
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
  for (const key of [
    "endpoint",
    "iam",
    "method",
    "status",
    "ip",
    "changed",
    "user-agent",
  ]) {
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
    const res = await listAccessLogs(params);
    if (seq !== reqSeq) return;

    histogram = res?.histogram ?? [];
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
    loadError = err?.message || "Failed to load access logs.";
    if (isManual || items.length > 0 || (targetView === "top" && topData)) {
      toast.error("Failed to load access log", loadError);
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
  range = "24h";
  page = 1;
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

function endpointChipToHistogramKind(raw) {
  const v = String(raw ?? "").trim().toLowerCase();
  if (v === "iam" || v === "/iam") return "iam";
  if (v === "whois" || v === "/whois") return "whois";
  if (
    v === "whoami" ||
    v === "/whoami" ||
    v === "whoami_headers" ||
    v === "/whoami/headers" ||
    v === "whoami/headers"
  ) {
    return "whoami";
  }
  return null;
}

const activeHistogramKind = $derived.by(() => {
  const endpointChips = filterChips.filter((c) => c.key === "endpoint");
  return endpointChips.length === 1
    ? endpointChipToHistogramKind(endpointChips[0].value)
    : null;
});

const hasActiveFilter = $derived(
  filterChips.length > 0 ||
    Boolean(committedText) ||
    Boolean(customRange) ||
    range !== "24h",
);

const topSections = $derived(
  ACCESS_TOP_GROUPS.map((g) => ({
    key: g.key,
    title: g.title,
    items: topData?.groups?.[g.key] ?? [],
  })),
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
        label="Filter access log"
        placeholder="Filter access log (endpoint: iam: method: status: ip: changed: user-agent:) or search…"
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
  <!-- Stacked Traffic Histogram -->
  <Histogram
    buckets={histogram}
    {range}
    slice={customRange}
    activeKind={activeHistogramKind}
    onpick={(fromMs, toMs) => {
      customRange = { fromMs, toMs };
      page = 1;
    }}
    onclear={() => {
      customRange = null;
      page = 1;
    }}
  />

  {#if viewMode === "top"}
    {#if loadError && !topData}
      <div class="rounded-xl border border-border bg-card shadow-panel">
        <Empty icon="alert" title="Couldn't load access log">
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
          No requests matched your selected time window or filters.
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
      class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none transition-opacity focus-visible:ring-2 focus-visible:ring-ring/60 motion-reduce:transition-none {loading
        ? 'opacity-65'
        : ''}"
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
