<script>
import { untrack } from "svelte";
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Empty from "../components/Empty.svelte";
import FilterBar from "../components/FilterBar.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Pagination from "../components/Pagination.svelte";
import Tag from "../components/Tag.svelte";
import TimeRangePicker from "../components/TimeRangePicker.svelte";
import TopBreakdown from "../components/TopBreakdown.svelte";
import { listAuditLogs } from "../lib/api.js";
import { addUniqueChip } from "../lib/filterQuery.js";
import { formatDateTime, formatRelative } from "../lib/format.js";
import { app } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";
import AuditDrawer from "./AuditDrawer.svelte";

const FILTER_SCHEMA = [
  {
    key: "category",
    label: "Category",
    description: "Audit event category",
    options: [
      { value: "auth", label: "auth", description: "OIDC logins & sessions" },
      { value: "record", label: "record", description: "IAM records & aliases" },
      { value: "ddns", label: "ddns", description: "Dynamic DNS rules" },
      { value: "secret", label: "secret", description: "Provider secrets" },
      { value: "webhook", label: "webhook", description: "HTTP webhooks" },
      { value: "touch", label: "touch", description: "Touch file rules" },
      { value: "settings", label: "settings", description: "Retention & backups" },
    ],
  },
  { key: "action", label: "Action", description: "Audit action name" },
  { key: "actor", label: "Actor", description: "Admin email, sub, or system" },
  { key: "target", label: "Target", description: "Affected resource" },
  { key: "ip", label: "IP", description: "Client IP address" },
];

const AUDIT_TOP_GROUPS = [
  { key: "categories", title: "Top Categories" },
  { key: "actions", title: "Top Actions" },
  { key: "actors", title: "Top Actors" },
  { key: "targets", title: "Top Targets" },
  { key: "ips", title: "Top IPs" },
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
let reqSeq = 0;
let suppressedQuerySig = "";

$effect(() => () => clearTimeout(debounceTimer));

function chipsSig(list) {
  return (list ?? []).map((c) => `${c?.key ?? ""}\0${c?.value ?? ""}`).join("\n");
}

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
  for (const key of ["category", "action", "actor", "target", "ip"]) {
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
    const res = await listAuditLogs(params);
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
    loadError = err?.message || "Failed to load audit log.";
    if (isManual || items.length > 0 || (targetView === "top" && topData)) {
      toast.error("Failed to load audit log", loadError);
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

function categoryTone(cat) {
  if (cat === "auth") return "brand";
  if (cat === "record") return "success";
  if (cat === "secret") return "warning";
  if (cat === "ddns" || cat === "webhook" || cat === "touch") return "outline";
  if (cat === "settings") return "warning";
  return "neutral";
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
  AUDIT_TOP_GROUPS.map((g) => ({
    key: g.key,
    title: g.title,
    items: topData?.groups?.[g.key] ?? [],
  })),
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
        label="Filter audit log"
        placeholder="Filter audit log (category: action: actor: target: ip:) or search…"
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
        <Empty icon="alert" title="Couldn't load audit log">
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
          No administrative events matched your selected time window or filters.
        {:else}
          OIDC sign-ins, record edits, token rotations, DDNS/webhook tests, and backup operations are logged here automatically.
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
      aria-label="Audit log entries"
      class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none transition-opacity focus-visible:ring-2 focus-visible:ring-ring/60 motion-reduce:transition-none {loading
        ? 'opacity-65'
        : ''}"
    >
      <table class="who-table w-full text-left text-sm">
        <caption class="sr-only">Audit log entries</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">Summary</th>
            <th scope="col" class="w-[180px] px-2.5 py-2.5 font-medium">Action</th>
            <th scope="col" class="w-[20%] px-2.5 py-2.5 font-medium">Actor</th>
            <th scope="col" class="who-col-wide w-[144px] px-2.5 py-2.5 font-medium">IP</th>
            <th scope="col" class="who-col-time w-[158px] pl-2 pr-4 py-2.5 text-right font-medium">Timestamp</th>
          </tr>
        </thead>
        <tbody>
          {#each items as row (row.id)}
            <tr
              tabindex="0"
              aria-label="Inspect audit event {row.action} at {formatDateTime(row.createdAt)}"
              onclick={() => (selectedEntry = row)}
              onkeydown={(e) => handleRowKeydown(e, row)}
              class="cursor-pointer transition-colors hover:bg-muted/45 focus-visible:bg-muted/55 focus-visible:outline-none"
            >
              <th scope="row" class="who-slot-primary px-4 py-3 font-normal" title={row.summary}>
                <div class="flex min-w-0 flex-col gap-0.5">
                  <span class="block truncate text-sm font-medium text-foreground">
                    {row.summary}
                  </span>
                  {#if row.target}
                    <span
                      class="who-sub-wide block truncate font-mono text-[11px] text-faint-foreground"
                      title={row.target}
                    >
                      Target: {row.target}
                    </span>
                  {/if}
                </div>
              </th>

              <td data-col="Action" class="who-slot-trail px-2.5 py-3">
                <div class="flex min-w-0 flex-nowrap items-center gap-1.5">
                  <Tag tone={categoryTone(row.category)}>
                    {row.category}
                  </Tag>
                  <code
                    class="who-sub-wide min-w-0 truncate font-mono text-xs text-muted-foreground"
                    title={row.action}
                  >
                    {row.action}
                  </code>
                </div>
              </td>

              <td
                data-col="Actor"
                class="who-slot-secondary px-2.5 py-3"
                title={row.actorEmail || row.actorSub || "system"}
              >
                <div class="flex min-w-0 flex-col gap-0.5">
                  <span class="block truncate text-xs font-medium text-foreground">
                    {row.actorEmail || row.actorSub || "system"}
                  </span>
                  {#if row.actorEmail && row.actorSub}
                    <span
                      class="who-sub-wide block truncate font-mono text-[10.5px] text-faint-foreground"
                      title={row.actorSub}
                    >
                      {row.actorSub}
                    </span>
                  {/if}
                </div>
              </td>

              <td data-col="IP" class="who-col-wide px-2.5 py-3">
                {#if row.ip}
                  <CopyText inline value={row.ip} label="Copy actor IP" class="-ms-1.5" />
                {:else}
                  <span class="text-xs text-faint-foreground">—</span>
                {/if}
              </td>

              <td
                data-col="Timestamp"
                class="who-slot-meta who-col-time pl-2 pr-4 py-3 text-right tabular-nums"
                title={formatDateTime(row.createdAt)}
              >
                <div class="who-time-cell">
                  <span class="text-xs text-foreground">
                    {formatRelative(row.createdAt)}
                  </span>
                  <span class="who-time-exact font-mono text-[10.5px] text-faint-foreground">
                    {formatDateTime(row.createdAt)}
                  </span>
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

<AuditDrawer
  entry={selectedEntry}
  {categoryTone}
  onclose={() => (selectedEntry = null)}
/>
