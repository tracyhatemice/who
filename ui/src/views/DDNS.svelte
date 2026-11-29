<script>
import { untrack } from "svelte";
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
  deleteDDNS,
  listDDNS,
  listRecords,
  listSecrets,
  testDDNS,
  updateDDNS,
} from "../lib/api.js";
import { matchesClientFilters } from "../lib/filterQuery.js";
import {
  deliveryStatusLabel,
  formatDateTime,
  formatDurationMs,
  formatRelative,
} from "../lib/format.js";
import { paginateSlice } from "../lib/pagination.js";
import {
  DEFAULT_PROVIDER_ID,
  PROVIDERS,
  providerLabel,
} from "../lib/providers.js";
import {
  app,
  bumpDataVersion,
  openRecordDrawer,
} from "../lib/state.svelte.js";
import { confirmDialog, toast } from "../lib/toast.svelte.js";
import DDNSModal from "./DDNSModal.svelte";

const FILTER_SCHEMA = [
  { key: "iam", label: "IAM", description: "Target IAM record" },
  {
    key: "provider",
    label: "Provider",
    description: "DNS provider",
    options: PROVIDERS.map((p) => ({
      value: p.id,
      label: p.label,
      description: p.id,
    })),
  },
  { key: "secret", label: "Secret", description: "Provider secret name" },
  { key: "domain", label: "Domain", description: "DNS record FQDN" },
  { key: "zone", label: "Zone", description: "DNS zone ID" },
  {
    key: "ip-version",
    label: "IP Version",
    description: "DNS record family",
    options: [
      { value: "auto", label: "auto", description: "A / AAAA" },
      { value: "ipv4", label: "ipv4", description: "A only" },
      { value: "ipv6", label: "ipv6", description: "AAAA only" },
    ],
  },
  {
    key: "status",
    label: "Status",
    description: "Rule state or last delivery",
    options: [
      { value: "enabled", label: "enabled", description: "Rule active" },
      { value: "paused", label: "paused", description: "Rule disabled" },
      { value: "ok", label: "ok", description: "Last delivery succeeded" },
      { value: "error", label: "error", description: "Last delivery failed" },
    ],
  },
];

const DDNS_MATCHERS = {
  iam: (r, v) => r.iam.toLowerCase().includes(v.toLowerCase()),
  provider: (r, v) => {
    const q = v.toLowerCase();
    return (
      (r.provider || "").toLowerCase().includes(q) ||
      providerLabel(r.provider).toLowerCase().includes(q)
    );
  },
  secret: (r, v) => {
    const q = v.toLowerCase();
    const label = r.secretName || `#${r.secretId}`;
    return label.toLowerCase().includes(q);
  },
  domain: (r, v) => (r.domain || "").toLowerCase().includes(v.toLowerCase()),
  zone: (r, v) => (r.zoneId ?? "").toLowerCase().includes(v.toLowerCase()),
  "ip-version": (r, v) =>
    (r.ipVersion || "auto").toLowerCase() === v.toLowerCase(),
  status: (r, v) => {
    const q = v.toLowerCase();
    if (q === "enabled") return Boolean(r.enabled);
    if (q === "paused") return !r.enabled;
    if (q === "ok") return r.lastDelivery?.status === "ok";
    if (q === "error") return r.lastDelivery?.status === "error";
    return false;
  },
  text: (r) => [
    r.iam,
    r.domain,
    r.zoneId,
    r.provider,
    providerLabel(r.provider),
    r.secretName,
    r.ipVersion || "auto",
    r.lastDelivery?.error,
  ],
};

let rules = $state([]);
let existingRecords = $state([]);
let secrets = $state([]);
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");
let filterChips = $state([]);
let filterText = $state("");
let page = $state(1);
let pageSize = $state(25);

let busyId = $state(null);
let syncingId = $state(null);

let modalOpen = $state(false);
let modalMode = $state("create");
let modalRule = $state(null);

let reqSeq = 0;

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else if (!rules.length) loading = true;

  try {
    const [ddnsRes, recRes, secRes] = await Promise.all([
      listDDNS(),
      listRecords(),
      listSecrets(),
    ]);
    if (seq !== reqSeq) return;
    rules = ddnsRes?.items ?? [];
    existingRecords = recRes?.items ?? [];
    secrets = secRes?.items ?? [];
    loadError = "";
  } catch (err) {
    if (seq !== reqSeq) return;
    loadError = err?.message || "Failed to load DDNS rules.";
    if (isManual) toast.error("Failed to refresh DDNS rules", loadError);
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
  const providers = new Set();
  const secretNames = new Set();
  const domains = new Set();
  const zones = new Set();
  for (const r of rules) {
    if (r.iam) iams.add(r.iam);
    if (r.provider) providers.add(r.provider);
    if (r.secretName) secretNames.add(r.secretName);
    if (r.domain) domains.add(r.domain);
    if (r.zoneId) zones.add(r.zoneId);
  }
  return {
    iam: [...iams].sort(),
    provider: [...providers].sort(),
    secret: [...secretNames].sort(),
    domain: [...domains].sort(),
    zone: [...zones].sort(),
  };
});

const filteredRules = $derived.by(() =>
  rules.filter((r) =>
    matchesClientFilters(r, filterChips, filterText, DDNS_MATCHERS),
  ),
);

const paged = $derived(paginateSlice(filteredRules, page, pageSize));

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

function ipVersionBadge(ipVersion) {
  if (ipVersion === "ipv4") return { label: "IPv4 · A", tone: "success" };
  if (ipVersion === "ipv6") return { label: "IPv6 · AAAA", tone: "brand" };
  return { label: "Auto · A/AAAA", tone: "outline" };
}

function openCreate() {
  modalMode = "create";
  modalRule = null;
  modalOpen = true;
}

async function handleToggle(rule, nextEnabled) {
  busyId = rule.id;
  try {
    await updateDDNS(rule.id, {
      iam: rule.iam,
      provider: rule.provider || DEFAULT_PROVIDER_ID,
      secretId: rule.secretId,
      domain: rule.domain,
      ipVersion: rule.ipVersion,
      zoneId: rule.zoneId,
      ttl: rule.ttl,
      enabled: nextEnabled,
    });
    toast.success(`${nextEnabled ? "Enabled" : "Paused"} ${rule.domain}`);
    bumpDataVersion();
  } catch (err) {
    toast.error(`Couldn't update ${rule.domain}`, err?.message);
    load(false);
  } finally {
    busyId = null;
  }
}

async function handleSync(rule) {
  syncingId = rule.id;
  const provName = providerLabel(rule.provider);
  try {
    const res = await testDDNS(rule.id);
    if (res.status === "ok") {
      toast.success(
        `${provName} synced (${formatDurationMs(res.durationMs)})`,
        `${rule.domain} → ${res.ip || "current IP"}`,
      );
    } else {
      toast.error(
        `${provName} sync failed for ${rule.domain}`,
        res.error || `HTTP ${res.httpStatus}`,
      );
    }
    bumpDataVersion();
  } catch (err) {
    toast.error(`Cannot sync ${rule.domain}`, err?.message);
  } finally {
    syncingId = null;
  }
}

async function handleDelete(rule) {
  const provName = providerLabel(rule.provider);
  const zoneDetail = rule.zoneId
    ? ` (${provName} zone ${rule.zoneId})`
    : ` (${provName})`;
  const ok = await confirmDialog({
    title: `Delete DDNS rule for ${rule.domain}?`,
    description: `Changes to ${rule.iam} will stop updating ${rule.domain}${zoneDetail}. Existing DNS records at your provider are not deleted.`,
    confirmText: "Delete Rule",
    danger: true,
  });
  if (!ok) return;

  busyId = rule.id;
  try {
    await deleteDDNS(rule.id);
    toast.success(`Deleted ${rule.domain}`);
    bumpDataVersion();
  } catch (err) {
    toast.error(`Failed to delete ${rule.domain}`, err?.message);
  } finally {
    busyId = null;
  }
}
</script>

<PageHeader
  title="DDNS"
  description="Dynamic DNS rules automatically triggered on IP changes."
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
    <Button variant="primary" size="sm" onclick={openCreate}>
      <Icon name="plus" size={14} />
      New DDNS Rule
    </Button>
  {/snippet}

  <FilterBar
    schema={FILTER_SCHEMA}
    bind:chips={filterChips}
    bind:text={filterText}
    {facets}
    label="Filter DDNS rules"
    placeholder="Filter DDNS (iam: provider: secret: domain: zone: ip-version: status:) or search…"
    onchange={() => (page = 1)}
  />
</PageHeader>

<div class="flex flex-col gap-3 px-4 pt-4 pb-8 md:px-6">
  {#if loading && rules.length === 0}
    <div class="rounded-xl border border-border bg-card p-6 shadow-panel" aria-busy="true">
      <div class="flex flex-col gap-3">
        {#each [1, 2, 3] as idx (idx)}
          <div class="h-11 rounded-lg bg-muted"></div>
        {/each}
      </div>
    </div>
  {:else if loadError && rules.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="alert" title="Couldn't load DDNS rules">
        {loadError}
        {#snippet action()}
          <Button onclick={() => load(true)}>Retry</Button>
        {/snippet}
      </Empty>
    </div>
  {:else if rules.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="globe" title="No DDNS rules yet">
        Connect a DNS provider zone to automatically upsert <code class="font-mono text-xs">A</code> or <code class="font-mono text-xs">AAAA</code> records whenever an IAM host changes IP.
        {#snippet action()}
          <Button variant="primary" onclick={openCreate}>
            <Icon name="plus" size={14} />
            Create DDNS Rule
          </Button>
        {/snippet}
      </Empty>
    </div>
  {:else if filteredRules.length === 0}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="search" title="No matching DDNS rules">
        No DDNS rules matched your current search or filter criteria.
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
      aria-label="DDNS rules"
      class="who-table-region overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
    >
      <table class="who-resp-table w-full text-left text-sm">
        <caption class="sr-only">DDNS rules</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">Domain</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Provider &amp; Secret</th>
            <th scope="col" class="px-3 py-2.5 font-medium">IAM</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Type &amp; TTL</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Enabled</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Last Delivery</th>
            <th scope="col" class="px-4 py-2.5 text-right font-medium">Actions</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-border">
          {#each paged.items as rule (rule.id)}
            {@const badge = ipVersionBadge(rule.ipVersion)}
            {@const busy = busyId === rule.id}
            {@const syncing = syncingId === rule.id}
            <tr class="transition-colors hover:bg-muted/35">
              <th scope="row" class="px-4 py-3 font-normal">
                <div class="flex flex-col items-start gap-0.5">
                  <CopyText inline value={rule.domain} label="Copy domain" class="-ms-1.5 font-semibold" />
                  {#if rule.zoneId}
                    <span class="font-mono text-[11px] text-faint-foreground">
                      Zone: {rule.zoneId}
                    </span>
                  {/if}
                </div>
              </th>

              <td data-col="Provider & Secret" class="px-3 py-3 whitespace-nowrap">
                <div class="flex flex-wrap items-center gap-1.5">
                  <Tag tone="brand">{providerLabel(rule.provider)}</Tag>
                  <span class="inline-flex items-center gap-1 font-mono text-xs text-muted-foreground">
                    <Icon name="key" size={12} class="text-faint-foreground" />
                    <span>{rule.secretName || `#${rule.secretId}`}</span>
                  </span>
                </div>
              </td>

              <td data-col="IAM" class="px-3 py-3 whitespace-nowrap">
                <button
                  type="button"
                  onclick={() => openRecordDrawer(rule.iam)}
                  class="inline-flex items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-xs text-foreground transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60"
                >
                  {rule.iam}
                </button>
              </td>

              <td data-col="Type & TTL" class="px-3 py-3 whitespace-nowrap">
                <div class="flex flex-wrap items-center gap-1.5">
                  <Tag tone={badge.tone}>{badge.label}</Tag>
                  <span class="font-mono text-xs tabular-nums text-muted-foreground">
                    {rule.ttl}s
                  </span>
                </div>
              </td>

              <td data-col="Enabled" class="px-3 py-3 whitespace-nowrap">
                <Switch
                  checked={rule.enabled}
                  disabled={busy}
                  label="DDNS rule for {rule.domain}"
                  onchange={(next) => handleToggle(rule, next)}
                />
              </td>

              <td data-col="Last Delivery" class="px-3 py-3">
                {#if rule.lastDelivery}
                  <div class="flex flex-col items-start gap-1">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <Tag
                        tone={rule.lastDelivery.status === "ok" ? "success" : "danger"}
                        dot
                        class="tabular-nums"
                      >
                        {deliveryStatusLabel(rule.lastDelivery)}
                      </Tag>
                      <span
                        class="text-xs tabular-nums text-muted-foreground"
                        title={formatDateTime(rule.lastDelivery.createdAt)}
                      >
                        {formatRelative(rule.lastDelivery.createdAt)}
                      </span>
                    </div>
                    {#if rule.lastDelivery.error}
                      <span class="max-w-xs truncate font-mono text-[11px] text-error" title={rule.lastDelivery.error}>
                        {rule.lastDelivery.error}
                      </span>
                    {/if}
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">Never</span>
                {/if}
              </td>

              <td data-col="Actions" class="px-4 py-3 text-right whitespace-nowrap">
                <div class="inline-flex flex-wrap items-center justify-end gap-1">
                  <Button
                    variant="secondary"
                    size="xs"
                    loading={syncing}
                    disabled={busy}
                    aria-label="Sync {rule.domain}"
                    title="Trigger DNS update now"
                    onclick={() => handleSync(rule)}
                  >
                    <Icon name="bolt" size={12.5} />
                    Sync
                  </Button>

                  <Button
                    variant="ghost"
                    size="xs"
                    disabled={busy || syncing}
                    aria-label="Edit {rule.domain}"
                    onclick={() => {
                      modalMode = "edit";
                      modalRule = rule;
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
                    disabled={busy || syncing}
                    aria-label="Delete {rule.domain}"
                    title="Delete {rule.domain}"
                    onclick={() => handleDelete(rule)}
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

<DDNSModal
  bind:open={modalOpen}
  mode={modalMode}
  rule={modalRule}
  {existingRecords}
  {secrets}
  onsecretcreated={(created) => {
    if (!secrets.some((s) => s.id === created.id)) {
      secrets = [...secrets, created];
    }
  }}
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
