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
  deliveryOutcomeLabel,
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
import DDNSDrawer from "./DDNSDrawer.svelte";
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
let selectedId = $state(null);

let modalOpen = $state(false);
let modalMode = $state("create");
let modalRule = $state(null);

const selectedRule = $derived(rules.find((r) => r.id === selectedId) ?? null);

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
    if (selectedId !== null && !rules.some((r) => r.id === selectedId)) {
      selectedId = null;
    }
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
    if (selectedId === rule.id) selectedId = null;
    toast.success(`Deleted ${rule.domain}`);
    bumpDataVersion();
  } catch (err) {
    toast.error(`Failed to delete ${rule.domain}`, err?.message);
  } finally {
    busyId = null;
  }
}

function openEdit(rule) {
  modalMode = "edit";
  modalRule = rule;
  modalOpen = true;
}

function handleRowKeydown(e, rule) {
  if (e.target !== e.currentTarget) return;
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    selectedId = rule.id;
  }
}

function buildCompactMenu(rule, busy, syncing) {
  return [
    {
      id: "inspect",
      label: "Inspect Details",
      icon: "info",
      disabled: busy,
      onclick: () => (selectedId = rule.id),
    },
    {
      id: "sync",
      label: "Sync Now",
      icon: "bolt",
      disabled: busy || syncing,
      onclick: () => handleSync(rule),
    },
    {
      id: "toggle",
      label: rule.enabled ? "Pause Rule" : "Enable Rule",
      icon: rule.enabled ? "lock" : "unlock",
      disabled: busy,
      onclick: () => handleToggle(rule, !rule.enabled),
    },
    {
      id: "edit",
      label: "Edit",
      icon: "edit",
      disabled: busy || syncing,
      onclick: () => openEdit(rule),
    },
    {
      id: "delete",
      label: "Delete Rule",
      icon: "trash",
      danger: true,
      disabled: busy || syncing,
      dividerBefore: true,
      onclick: () => handleDelete(rule),
    },
  ];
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
      leadingIcon="refresh"
      spinLeading
      loading={refreshing}
      onclick={() => load(true)}
    >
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
      <table class="who-table w-full text-left text-sm">
        <caption class="sr-only">DDNS rules</caption>
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">Domain</th>
            <th scope="col" class="who-col-wide w-[112px] px-2 py-2.5 font-medium">Provider</th>
            <th scope="col" class="w-[15%] px-2 py-2.5 font-medium">IAM</th>
            <th scope="col" class="who-col-wide w-[152px] px-2 py-2.5 font-medium">Type &amp; TTL</th>
            <th scope="col" class="who-col-med w-[70px] px-2 py-2.5 font-medium">Enabled</th>
            <th scope="col" class="w-[154px] px-2.5 py-2.5 font-medium">Last Delivery</th>
            <th scope="col" class="who-col-actions w-[174px] pl-2 pr-3 py-2.5 text-right font-medium">Actions</th>
          </tr>
        </thead>
        <tbody>
          {#each paged.items as rule (rule.id)}
            {@const badge = ipVersionBadge(rule.ipVersion)}
            {@const busy = busyId === rule.id}
            {@const syncing = syncingId === rule.id}
            <tr
              tabindex="0"
              aria-label="Inspect DDNS rule for {rule.domain}"
              onclick={() => (selectedId = rule.id)}
              onkeydown={(e) => handleRowKeydown(e, rule)}
              class="cursor-pointer transition-colors hover:bg-muted/45 focus-visible:bg-muted/55 focus-visible:outline-none"
            >
              <th scope="row" class="who-slot-primary px-4 py-3 font-normal" title={rule.domain}>
                <div class="flex min-w-0 items-center gap-1">
                  <span class="min-w-0 truncate font-mono text-xs font-semibold text-foreground">
                    {rule.domain}
                  </span>
                  <CopyText
                    iconOnly
                    value={rule.domain}
                    label="Copy domain"
                    class="who-copy-trail"
                  />
                </div>
              </th>

              <td data-col="Provider" class="who-col-wide px-2 py-3 whitespace-nowrap">
                <Tag tone="brand">{providerLabel(rule.provider)}</Tag>
              </td>

              <td data-col="IAM" class="who-slot-secondary px-2 py-3" title={rule.iam}>
                <button
                  type="button"
                  onclick={(e) => {
                    e.stopPropagation();
                    openRecordDrawer(rule.iam);
                  }}
                  class="who-iam-wide max-w-full min-w-0 items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-xs text-foreground transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60"
                >
                  <span class="truncate">{rule.iam}</span>
                </button>
                <span class="who-iam-narrow truncate font-mono text-xs text-muted-foreground">
                  {rule.iam}
                </span>
              </td>

              <td data-col="Type & TTL" class="who-col-wide px-2 py-3 whitespace-nowrap">
                <div class="flex flex-nowrap items-center gap-1.5">
                  <Tag tone={badge.tone}>{badge.label}</Tag>
                  <span class="font-mono text-xs tabular-nums text-muted-foreground">
                    {rule.ttl}s
                  </span>
                </div>
              </td>

              <td
                data-col="Enabled"
                class="who-col-med px-2 py-3 whitespace-nowrap"
                onclick={(e) => e.stopPropagation()}
              >
                <Switch
                  checked={rule.enabled}
                  disabled={busy}
                  label="DDNS rule for {rule.domain}"
                  onchange={(next) => handleToggle(rule, next)}
                />
              </td>

              <td data-col="Last Delivery" class="who-slot-meta px-2.5 py-3">
                {#if rule.lastDelivery}
                  <div class="who-iam-wide min-w-0">
                    <div
                      class="flex min-w-0 flex-col items-start gap-0.5"
                      title={rule.lastDelivery.error || formatDateTime(rule.lastDelivery.createdAt)}
                    >
                      <Tag
                        tone={rule.lastDelivery.status === "ok" ? "success" : "danger"}
                        dot
                        class="tabular-nums"
                      >
                        {deliveryStatusLabel(rule.lastDelivery)}
                      </Tag>
                      <span class="text-xs tabular-nums text-muted-foreground">
                        {formatRelative(rule.lastDelivery.createdAt)}
                      </span>
                    </div>
                  </div>
                  <div class="who-iam-narrow">
                    <Tag
                      tone={rule.lastDelivery.status === "ok" ? "success" : "danger"}
                      dot
                      class="tabular-nums"
                    >
                      {deliveryOutcomeLabel(rule.lastDelivery)}
                    </Tag>
                  </div>
                {:else}
                  <div class="who-iam-wide">
                    <span class="text-xs text-faint-foreground">
                      {rule.enabled ? "Never" : "Paused"}
                    </span>
                  </div>
                  <div class="who-iam-narrow">
                    <Tag tone="neutral">{rule.enabled ? "Never" : "Paused"}</Tag>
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
                    leadingIcon="bolt"
                    iconSize={12.5}
                    loading={syncing}
                    disabled={busy}
                    aria-label="Sync {rule.domain}"
                    title="Trigger DNS update now"
                    onclick={() => handleSync(rule)}
                  >
                    Sync
                  </Button>

                  <Button
                    variant="ghost"
                    size="xs"
                    disabled={busy || syncing}
                    aria-label="Edit {rule.domain}"
                    onclick={() => openEdit(rule)}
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

                <div class="who-actions-compact">
                  <ActionMenu
                    label="Actions for {rule.domain}"
                    disabled={busy}
                    items={buildCompactMenu(rule, busy, syncing)}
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

<DDNSDrawer
  rule={selectedRule}
  busy={selectedRule ? busyId === selectedRule.id : false}
  syncing={selectedRule ? syncingId === selectedRule.id : false}
  onclose={() => (selectedId = null)}
  ontoggle={handleToggle}
  onsync={handleSync}
  onedit={openEdit}
  ondelete={handleDelete}
/>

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
