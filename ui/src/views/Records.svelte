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
import Tag from "../components/Tag.svelte";
import {
  clearRecordToken,
  deleteRecord,
  listRecords,
  persistRecord,
  rotateRecordToken,
  syncRecord,
} from "../lib/api.js";
import { matchesClientFilters } from "../lib/filterQuery.js";
import {
  formatDateTime,
  formatRelative,
  isIPv6,
  recordBadges,
} from "../lib/format.js";
import { paginateSlice } from "../lib/pagination.js";
import {
  app,
  bumpDataVersion,
  openRecordDrawer,
} from "../lib/state.svelte.js";
import { confirmDialog, toast } from "../lib/toast.svelte.js";

const FILTER_SCHEMA = [
  {
    key: "state",
    label: "State",
    description: "Storage persistence",
    options: [
      { value: "persisted", label: "persisted", description: "Stored in SQLite" },
      { value: "ephemeral", label: "ephemeral", description: "In-memory only" },
    ],
  },
  {
    key: "type",
    label: "Type",
    description: "Record kind or IP family",
    options: [
      { value: "ipv4", label: "ipv4", description: "IPv4 host" },
      { value: "ipv6", label: "ipv6", description: "IPv6 host" },
      { value: "alias", label: "alias", description: "Alias group" },
      { value: "unset", label: "unset", description: "No IP assigned" },
    ],
  },
  {
    key: "auth",
    label: "Auth",
    description: "/iam bearer token requirement",
    options: [
      { value: "token", label: "token", description: "Bearer token required" },
      { value: "open", label: "open", description: "Open /iam endpoint" },
    ],
  },
  { key: "iam", label: "IAM", description: "Record name" },
  { key: "ip", label: "IP", description: "Current IP address" },
  { key: "member", label: "Member", description: "Alias member name" },
];

const RECORD_MATCHERS = {
  state: (r, v) => {
    const q = v.toLowerCase();
    if (q === "persisted") return !r.ephemeral;
    if (q === "ephemeral") return Boolean(r.ephemeral);
    return false;
  },
  type: (r, v) => {
    const q = v.toLowerCase();
    if (q === "alias") return Boolean(r.isAlias);
    if (r.isAlias) return false;
    const ip = r.ip || r.ips?.[0] || "";
    if (q === "unset") return !ip;
    if (!ip) return false;
    if (q === "ipv6") return isIPv6(ip);
    if (q === "ipv4") return !isIPv6(ip);
    return false;
  },
  auth: (r, v) => {
    const q = v.toLowerCase();
    if (r.isAlias) return false;
    if (q === "token") return Boolean(r.hasToken);
    if (q === "open") return !r.hasToken;
    return false;
  },
  iam: (r, v) => r.iam.toLowerCase().includes(v.toLowerCase()),
  ip: (r, v) => {
    const q = v.toLowerCase();
    return (
      (r.ip || "").toLowerCase().includes(q) ||
      (r.ips ?? []).some((addr) => addr.toLowerCase().includes(q))
    );
  },
  member: (r, v) =>
    (r.alias ?? []).some((m) => m.toLowerCase().includes(v.toLowerCase())),
  text: (r) => [r.iam, r.ip, ...(r.ips ?? []), ...(r.alias ?? [])],
};

let {
  onopenmodal = undefined,
  ontokenrevealed = undefined,
} = $props();

let records = $state([]);
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");
let filterChips = $state([]);
let filterText = $state("");
let page = $state(1);
let pageSize = $state(25);
let busyIam = $state(null);
let syncingIam = $state(null);

let reqSeq = 0;

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else if (!records.length) loading = true;

  try {
    const res = await listRecords();
    if (seq !== reqSeq) return;
    records = res?.items ?? [];
    loadError = "";
  } catch (err) {
    if (seq !== reqSeq) return;
    loadError = err?.message || "Failed to load records.";
    if (isManual) toast.error("Failed to refresh records", loadError);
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
  const ips = new Set();
  const members = new Set();
  for (const r of records) {
    if (r.iam) iams.add(r.iam);
    if (r.ip) ips.add(r.ip);
    for (const addr of r.ips ?? []) {
      if (addr) ips.add(addr);
    }
    for (const m of r.alias ?? []) {
      if (m) members.add(m);
    }
  }
  return {
    iam: [...iams].sort(),
    ip: [...ips].sort(),
    member: [...members].sort(),
  };
});

const filteredRecords = $derived.by(() =>
  records.filter((r) =>
    matchesClientFilters(r, filterChips, filterText, RECORD_MATCHERS),
  ),
);

const paged = $derived(paginateSlice(filteredRecords, page, pageSize));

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

async function handlePersist(e, r) {
  e?.stopPropagation?.();
  busyIam = r.iam;
  try {
    await persistRecord(r.iam);
    toast.success(`Persisted ${r.iam}`);
    bumpDataVersion();
  } catch (err) {
    toast.error(`Couldn't persist ${r.iam}`, err?.message);
  } finally {
    busyIam = null;
  }
}

async function handleSync(e, r) {
  e?.stopPropagation?.();
  busyIam = r.iam;
  syncingIam = r.iam;
  try {
    const res = await syncRecord(r.iam);
    toast.success(
      `Synced ${r.iam}`,
      res?.ip ? `Side effects dispatched for ${res.ip}` : "",
    );
    setTimeout(() => bumpDataVersion(), 350);
  } catch (err) {
    toast.error(`Sync failed for ${r.iam}`, err?.message);
  } finally {
    busyIam = null;
    syncingIam = null;
  }
}

async function handleRotateToken(e, r) {
  e?.stopPropagation?.();
  if (r.hasToken) {
    const ok = await confirmDialog({
      title: `Rotate bearer token for ${r.iam}?`,
      description:
        "Existing clients using the current token will receive 401 Unauthorized until updated with the new token.",
      confirmText: "Rotate Token",
      danger: true,
    });
    if (!ok) return;
  }
  busyIam = r.iam;
  try {
    const res = await rotateRecordToken(r.iam);
    bumpDataVersion();
    ontokenrevealed?.({ iam: r.iam, token: res.token });
  } catch (err) {
    toast.error(`Failed to rotate token for ${r.iam}`, err?.message);
  } finally {
    busyIam = null;
  }
}

async function handleClearToken(e, r) {
  e?.stopPropagation?.();
  const ok = await confirmDialog({
    title: `Clear bearer token for ${r.iam}?`,
    description: `Anyone able to reach /iam/${r.iam} will be able to update this record without a token.`,
    confirmText: "Clear Token",
    danger: true,
  });
  if (!ok) return;
  busyIam = r.iam;
  try {
    await clearRecordToken(r.iam);
    toast.success(`Cleared token on ${r.iam}`);
    bumpDataVersion();
  } catch (err) {
    toast.error("Failed to clear token", err?.message);
  } finally {
    busyIam = null;
  }
}

async function handleDelete(e, r) {
  e?.stopPropagation?.();
  const ok = await confirmDialog({
    title: `Delete ${r.iam}?`,
    description: r.ephemeral
      ? "This clears the ephemeral in-memory IP mapping immediately."
      : "This deletes the record and its stored IP mapping from SQLite and memory.",
    confirmText: "Delete",
    danger: true,
  });
  if (!ok) return;
  busyIam = r.iam;
  try {
    await deleteRecord(r.iam);
    if (app.drawerIam === r.iam) app.drawerIam = null;
    toast.success(`Deleted ${r.iam}`);
    bumpDataVersion();
  } catch (err) {
    toast.error(`Failed to delete ${r.iam}`, err?.message);
  } finally {
    busyIam = null;
  }
}

function buildRowMenuItems(r, busy) {
  const items = [
    {
      id: "history",
      label: "Inspect History",
      icon: "history",
      disabled: busy,
      onclick: () => openRecordDrawer(r.iam),
    },
  ];
  if (r.ephemeral) {
    items.push({
      id: "persist",
      label: "Persist to SQLite",
      icon: "persist",
      disabled: busy,
      dividerBefore: true,
      onclick: () => handlePersist(null, r),
    });
  } else if (!r.isAlias) {
    items.push({
      id: "token",
      label: r.hasToken ? "Rotate Token" : "Add Token",
      icon: "key",
      disabled: busy,
      dividerBefore: true,
      onclick: () => handleRotateToken(null, r),
    });
    if (r.hasToken) {
      items.push({
        id: "clear-token",
        label: "Clear Token",
        icon: "unlock",
        danger: true,
        disabled: busy,
        onclick: () => handleClearToken(null, r),
      });
    }
  }
  return items;
}

function buildCompactRowMenuItems(r, busy, syncDisabled) {
  const items = [
    {
      id: "history",
      label: "Inspect History",
      icon: "history",
      disabled: busy,
      onclick: () => openRecordDrawer(r.iam),
    },
    {
      id: "sync",
      label: "Sync Side Effects",
      icon: "bolt",
      disabled: syncDisabled,
      onclick: () => handleSync(null, r),
    },
    {
      id: "edit",
      label: r.ephemeral ? "Persist & Edit" : "Edit",
      icon: "edit",
      disabled: busy,
      onclick: () => onopenmodal?.(r.ephemeral ? "create" : "edit", r, records),
    },
  ];
  if (r.ephemeral) {
    items.push({
      id: "persist",
      label: "Persist to SQLite",
      icon: "persist",
      disabled: busy,
      dividerBefore: true,
      onclick: () => handlePersist(null, r),
    });
  } else if (!r.isAlias) {
    items.push({
      id: "token",
      label: r.hasToken ? "Rotate Token" : "Add Token",
      icon: "key",
      disabled: busy,
      dividerBefore: true,
      onclick: () => handleRotateToken(null, r),
    });
    if (r.hasToken) {
      items.push({
        id: "clear-token",
        label: "Clear Token",
        icon: "unlock",
        danger: true,
        disabled: busy,
        onclick: () => handleClearToken(null, r),
      });
    }
  }
  items.push({
    id: "delete",
    label: "Delete",
    icon: "trash",
    danger: true,
    disabled: busy,
    dividerBefore: true,
    onclick: () => handleDelete(null, r),
  });
  return items;
}

function syncTooltip(r) {
  if (r.isAlias) return "Aliases cannot be synced directly — sync member records instead";
  if (r.ephemeral) return "Persist this ephemeral record before syncing side effects";
  if (!r.ip) return "Set an IP address before syncing";
  return "Trigger DDNS, webhook, and touch deliveries now";
}

function handleRowKeydown(e, iam) {
  if (e.target !== e.currentTarget) return;
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    openRecordDrawer(iam);
  }
}
</script>

<PageHeader
  title="Records"
  description="Manage persisted IAM hosts, multi-record aliases, ephemeral entries, and bearer tokens."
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
      onclick={() => onopenmodal?.("create", null, records)}
    >
      <Icon name="plus" size={14} />
      New Record
    </Button>
  {/snippet}

  <FilterBar
    schema={FILTER_SCHEMA}
    bind:chips={filterChips}
    bind:text={filterText}
    {facets}
    label="Filter records"
    placeholder="Filter records (state: type: auth: iam: ip: member:) or search…"
    onchange={() => (page = 1)}
  />
</PageHeader>

<div class="flex flex-col gap-3 px-4 pt-4 pb-8 md:px-6">
  {#if loading && records.length === 0}
    <div class="rounded-xl border border-border bg-card p-6 shadow-panel" aria-busy="true">
      <div class="flex flex-col gap-3">
        {#each [1, 2, 3, 4] as row (row)}
          <div class="h-10 rounded-lg bg-muted"></div>
        {/each}
      </div>
    </div>
  {:else if loadError && records.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="alert" title="Couldn't load records">
        {loadError}
        {#snippet action()}
          <Button onclick={() => load(true)}>Retry</Button>
        {/snippet}
      </Empty>
    </div>
  {:else if records.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="globe" title="No IAM records yet">
        Create a persisted host record or alias, or send a <code class="font-mono text-xs">GET /iam/&#123;name&#125;</code> request from any router or script.
        {#snippet action()}
          <Button
            variant="primary"
            onclick={() => onopenmodal?.("create", null, records)}
          >
            <Icon name="plus" size={14} />
            Create First Record
          </Button>
        {/snippet}
      </Empty>
    </div>
  {:else if filteredRecords.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="search" title="No matching records">
        No records matched your current search or filter criteria.
        {#snippet action()}
          {#if hasActiveFilters}
            <Button onclick={resetFilters}>Reset filters</Button>
          {/if}
        {/snippet}
      </Empty>
    </div>
  {:else}
    <!-- Responsive data table container (modern-web-guidance `responsive-table`) -->
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div
      tabindex="0"
      role="region"
      aria-label="IAM records and aliases"
      class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
    >
      <table class="who-table w-full text-left text-sm">
        <caption class="sr-only">IAM records and aliases</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">IAM Name</th>
            <th scope="col" class="who-col-med w-[138px] px-2.5 py-2.5 font-medium">State &amp; Type</th>
            <th scope="col" class="w-[18%] px-2.5 py-2.5 font-medium">Current IP(s)</th>
            <th scope="col" class="who-col-time w-[152px] px-2.5 py-2.5 font-medium">Last Change</th>
            <th scope="col" class="who-col-wide w-[112px] px-2.5 py-2.5 font-medium">Side Effects</th>
            <th scope="col" class="who-col-wide w-[82px] px-2.5 py-2.5 font-medium">/iam Auth</th>
            <th scope="col" class="who-col-actions w-[198px] pl-2 pr-3 py-2.5 text-right font-medium">Actions</th>
          </tr>
        </thead>
        <tbody>
          {#each paged.items as r (r.iam)}
            {@const totalSideEffects = (r.ddnsCount ?? 0) + (r.webhookCount ?? 0) + (r.touchCount ?? 0)}
            {@const busy = busyIam === r.iam}
            {@const syncing = syncingIam === r.iam}
            {@const syncDisabled = busy || r.isAlias || r.ephemeral || !r.ip}
            {@const sideEffectsText = [
              r.ddnsCount ? `${r.ddnsCount} DNS` : "",
              r.webhookCount ? `${r.webhookCount} Hook` : "",
              r.touchCount ? `${r.touchCount} Touch` : "",
            ]
              .filter(Boolean)
              .join(" · ")}
            <tr
              tabindex="0"
              aria-label="Inspect history for {r.iam}"
              onclick={() => openRecordDrawer(r.iam)}
              onkeydown={(e) => handleRowKeydown(e, r.iam)}
              class="cursor-pointer transition-colors hover:bg-muted/45 focus-visible:bg-muted/55 focus-visible:outline-none"
            >
              <!-- IAM Name (Row Header) -->
              <th scope="row" class="who-slot-primary px-4 py-3 font-normal" title={r.iam}>
                <span class="block truncate font-mono text-[13px] font-semibold text-foreground">
                  {r.iam}
                </span>
              </th>

              <!-- State & Type Badges -->
              <td data-col="State & Type" class="who-col-med px-2.5 py-3">
                <div class="flex flex-nowrap items-center gap-1">
                  {#each recordBadges(r) as b (b.label)}
                    <Tag tone={b.tone} dot={Boolean(b.dot)}>{b.label}</Tag>
                  {/each}
                </div>
              </td>

              <!-- Current IP(s) -->
              <td data-col="Current IP(s)" class="who-slot-secondary px-2.5 py-3">
                {#if r.ips?.length}
                  <div class="flex min-w-0 flex-nowrap items-center gap-1">
                    <CopyText inline value={r.ips[0]} label="Copy IP" class="who-copy-inline-nudge -ms-1.5" />
                    {#if r.ips.length > 1}
                      <Tag tone="neutral" class="tabular-nums">
                        +{r.ips.length - 1}
                      </Tag>
                    {/if}
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">—</span>
                {/if}
              </td>

              <!-- Last Change -->
              <td data-col="Last Change" class="who-slot-meta who-col-time px-2.5 py-3 tabular-nums">
                {#if r.lastUpdate > 0}
                  <div class="who-time-cell who-time-cell-start" title={formatDateTime(r.lastUpdate)}>
                    <span class="text-xs text-foreground">
                      {formatRelative(r.lastUpdate)}
                    </span>
                    <span class="who-time-exact font-mono text-[10.5px] text-faint-foreground">
                      {formatDateTime(r.lastUpdate)}
                    </span>
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">Never</span>
                {/if}
              </td>

              <!-- Side Effects -->
              <td data-col="Side Effects" class="who-col-wide px-2.5 py-3 tabular-nums">
                {#if totalSideEffects > 0}
                  <div class="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground" title={sideEffectsText}>
                    {#if r.lastDelivery}
                      <span
                        title="Last delivery: {r.lastDelivery.status}"
                        class="size-2 shrink-0 rounded-full {r.lastDelivery.status === 'ok'
                          ? 'bg-success'
                          : 'bg-error'}"
                      ></span>
                    {/if}
                    <span class="truncate">{sideEffectsText}</span>
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">None</span>
                {/if}
              </td>

              <!-- Auth Status -->
              <td data-col="/iam Auth" class="who-col-wide px-2.5 py-3 whitespace-nowrap">
                {#if r.isAlias}
                  <span class="text-xs text-faint-foreground">—</span>
                {:else if r.hasToken}
                  <Tag tone="brand" dot>Token</Tag>
                {:else}
                  <Tag tone="neutral">Open</Tag>
                {/if}
              </td>

              <!-- Aligned Row Actions: Desktop inline strip + Medium/Narrow ActionMenu -->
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
                    loading={syncing}
                    disabled={syncDisabled}
                    aria-label="Sync {r.iam}"
                    title={syncTooltip(r)}
                    onclick={(e) => handleSync(e, r)}
                  >
                    Sync
                  </Button>

                  <Button
                    variant="ghost"
                    size="xs"
                    disabled={busy}
                    aria-label="Edit {r.iam}"
                    title={r.ephemeral
                      ? "Persist and edit this ephemeral record"
                      : r.isAlias
                        ? "Edit alias members"
                        : "Edit IP address"}
                    onclick={(e) => {
                      e.stopPropagation();
                      onopenmodal?.(r.ephemeral ? "create" : "edit", r, records);
                    }}
                  >
                    <Icon name="edit" size={12.5} />
                    Edit
                  </Button>

                  <ActionMenu
                    label="More actions for {r.iam}"
                    disabled={busy}
                    items={buildRowMenuItems(r, busy)}
                  />

                  <Button
                    variant="danger-ghost"
                    size="xs"
                    icon
                    disabled={busy}
                    aria-label="Delete {r.iam}"
                    title="Delete {r.iam}"
                    onclick={(e) => handleDelete(e, r)}
                  >
                    <Icon name="trash" size={13.5} />
                  </Button>
                </div>

                <div class="who-actions-compact">
                  <ActionMenu
                    label="Actions for {r.iam}"
                    disabled={busy}
                    items={buildCompactRowMenuItems(r, busy, syncDisabled)}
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
