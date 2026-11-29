<script>
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Empty from "../components/Empty.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Tag from "../components/Tag.svelte";
import {
  clearRecordToken,
  deleteRecord,
  listRecords,
  persistRecord,
  rotateRecordToken,
  syncRecord,
} from "../lib/api.js";
import {
  formatDateTime,
  formatNumber,
  formatRelative,
  recordBadges,
} from "../lib/format.js";
import {
  app,
  bumpDataVersion,
  openRecordDrawer,
} from "../lib/state.svelte.js";
import { confirmDialog, toast } from "../lib/toast.svelte.js";

let {
  onopenmodal = undefined,
  ontokenrevealed = undefined,
} = $props();

let records = $state([]);
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");
let query = $state("");
let filter = $state("all");
let busyIam = $state(null);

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
  load(false);
});

const counts = $derived({
  all: records.length,
  plain: records.filter((r) => !r.isAlias && !r.ephemeral).length,
  alias: records.filter((r) => r.isAlias).length,
  ephemeral: records.filter((r) => r.ephemeral).length,
  token: records.filter((r) => r.hasToken).length,
});

const FILTER_TABS = $derived([
  { id: "all", label: "All", count: counts.all },
  { id: "plain", label: "Persisted", count: counts.plain },
  { id: "alias", label: "Aliases", count: counts.alias },
  { id: "ephemeral", label: "Ephemeral", count: counts.ephemeral },
  { id: "token", label: "Token Protected", count: counts.token },
]);

const filteredRecords = $derived.by(() => {
  const q = query.trim().toLowerCase();
  return records.filter((r) => {
    if (filter === "plain" && (r.isAlias || r.ephemeral)) return false;
    if (filter === "alias" && !r.isAlias) return false;
    if (filter === "ephemeral" && !r.ephemeral) return false;
    if (filter === "token" && !r.hasToken) return false;

    if (!q) return true;
    if (r.iam.toLowerCase().includes(q)) return true;
    if ((r.ip || "").toLowerCase().includes(q)) return true;
    if ((r.ips ?? []).some((ip) => ip.toLowerCase().includes(q))) return true;
    if ((r.alias ?? []).some((m) => m.toLowerCase().includes(q))) return true;
    return false;
  });
});

async function handlePersist(e, r) {
  e.stopPropagation();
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
  e.stopPropagation();
  busyIam = r.iam;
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
  }
}

async function handleRotateToken(e, r) {
  e.stopPropagation();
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
  e.stopPropagation();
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
    toast.error(`Failed to clear token`, err?.message);
  } finally {
    busyIam = null;
  }
}

async function handleDelete(e, r) {
  e.stopPropagation();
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

function handleRowKeydown(e, iam) {
  if (e.target !== e.currentTarget) return;
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    openRecordDrawer(iam);
  }
}
</script>

<PageHeader
  title="Records & Aliases"
  description="Manage persisted IAM hosts, multi-record aliases, ephemeral entries, and bearer tokens."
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
      onclick={() => onopenmodal?.("create", null, records)}
    >
      <Icon name="plus" size={14} />
      New Record
    </Button>
  {/snippet}

  <!-- Search & Filter Toolbar -->
  <div class="flex w-full flex-wrap items-center justify-between gap-2.5">
    <div class="relative min-w-[15rem] flex-1 sm:max-w-xs">
      <Icon
        name="search"
        size={14}
        class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-faint-foreground"
      />
      <input
        id="record-search"
        data-search-input
        type="search"
        autocomplete="off"
        spellcheck="false"
        placeholder="Search name, IP, or member…"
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
      role="tablist"
      aria-label="Record type filter"
      class="flex flex-wrap items-center gap-1 rounded-lg border border-border bg-sidebar p-0.5"
    >
      {#each FILTER_TABS as tab (tab.id)}
        <button
          type="button"
          role="tab"
          aria-selected={filter === tab.id}
          onclick={() => (filter = tab.id)}
          class="inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium transition-colors {filter === tab.id
            ? 'bg-background text-foreground shadow-2xs'
            : 'text-muted-foreground hover:text-foreground'}"
        >
          <span>{tab.label}</span>
          <span class="tabular-nums text-[11px] text-faint-foreground">
            {formatNumber(tab.count)}
          </span>
        </button>
      {/each}
    </div>
  </div>
</PageHeader>

<div class="px-4 pt-4 pb-8 md:px-6">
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
    <!-- Responsive data table container (modern-web-guidance `responsive-table`) -->
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div
      tabindex="0"
      role="region"
      aria-label="IAM records and aliases"
      class="records-table-wrapper overflow-x-auto rounded-xl border border-border bg-card shadow-panel outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
    >
      <table class="records-table w-full text-left text-sm">
        <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
          <tr>
            <th scope="col" class="px-4 py-2.5 font-medium">IAM Name</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Type</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Current IP(s)</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Last Change</th>
            <th scope="col" class="px-3 py-2.5 font-medium">Integrations</th>
            <th scope="col" class="px-3 py-2.5 font-medium">/iam Auth</th>
            <th scope="col" class="px-4 py-2.5 text-right font-medium">Actions</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-border">
          {#each filteredRecords as r (r.iam)}
            {@const totalInt = (r.ddnsCount ?? 0) + (r.webhookCount ?? 0) + (r.touchCount ?? 0)}
            {@const busy = busyIam === r.iam}
            <tr
              tabindex="0"
              aria-label="Inspect history for {r.iam}"
              onclick={() => openRecordDrawer(r.iam)}
              onkeydown={(e) => handleRowKeydown(e, r.iam)}
              class="cursor-pointer transition-colors hover:bg-muted/45 focus-visible:bg-muted/55 focus-visible:outline-none"
            >
              <!-- IAM Name (Row Header) -->
              <th scope="row" class="px-4 py-3 font-normal">
                <div class="flex flex-col gap-0.5">
                  <span class="font-mono text-[13px] font-semibold text-foreground">
                    {r.iam}
                  </span>
                  {#if r.isAlias && r.alias?.length}
                    <span class="truncate font-mono text-[11px] text-muted-foreground">
                      → {r.alias.join(", ")}
                    </span>
                  {/if}
                </div>
              </th>

              <!-- Type Badges -->
              <td data-col="Type" class="px-3 py-3">
                <div class="flex flex-wrap items-center gap-1">
                  {#each recordBadges(r) as b (b.label)}
                    <Tag tone={b.tone}>{b.label}</Tag>
                  {/each}
                </div>
              </td>

              <!-- Current IP(s) -->
              <td data-col="Current IP(s)" class="px-3 py-3">
                {#if r.ips?.length}
                  <div class="flex flex-wrap items-center gap-1">
                    {#each r.ips.slice(0, 2) as addr, idx (`${idx}:${addr}`)}
                      <CopyText inline value={addr} label="Copy IP" />
                    {/each}
                    {#if r.ips.length > 2}
                      <Tag tone="neutral" class="tabular-nums">
                        +{r.ips.length - 2} more
                      </Tag>
                    {/if}
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">—</span>
                {/if}
              </td>

              <!-- Last Change -->
              <td data-col="Last Change" class="px-3 py-3 whitespace-nowrap tabular-nums">
                {#if r.lastUpdate > 0}
                  <div class="text-xs text-foreground">
                    {formatRelative(r.lastUpdate)}
                  </div>
                  <div class="font-mono text-[11px] text-faint-foreground">
                    {formatDateTime(r.lastUpdate)}
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">Never</span>
                {/if}
              </td>

              <!-- Integrations -->
              <td data-col="Integrations" class="px-3 py-3 whitespace-nowrap tabular-nums">
                {#if totalInt > 0}
                  <div class="flex items-center gap-1.5 text-xs text-muted-foreground">
                    {#if r.lastDelivery}
                      <span
                        title="Last delivery: {r.lastDelivery.status}"
                        class="size-2 shrink-0 rounded-full {r.lastDelivery.status === 'ok'
                          ? 'bg-success'
                          : 'bg-error'}"
                      ></span>
                    {/if}
                    <span>
                      {[
                        r.ddnsCount ? `${r.ddnsCount} DNS` : "",
                        r.webhookCount ? `${r.webhookCount} Hook` : "",
                        r.touchCount ? `${r.touchCount} Touch` : "",
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </span>
                  </div>
                {:else}
                  <span class="text-xs text-faint-foreground">None</span>
                {/if}
              </td>

              <!-- Auth Status -->
              <td data-col="/iam Auth" class="px-3 py-3 whitespace-nowrap">
                {#if r.isAlias}
                  <span class="text-xs text-faint-foreground">—</span>
                {:else if r.hasToken}
                  <Tag tone="brand" dot>Token</Tag>
                {:else}
                  <Tag tone="neutral">Open</Tag>
                {/if}
              </td>

              <!-- Actions -->
              <td
                data-col="Actions"
                class="px-4 py-3 text-right whitespace-nowrap"
                onclick={(e) => e.stopPropagation()}
              >
                <div class="inline-flex flex-wrap items-center justify-end gap-1">
                  {#if r.ephemeral}
                    <Button
                      variant="primary"
                      size="xs"
                      loading={busy}
                      onclick={(e) => handlePersist(e, r)}
                    >
                      <Icon name="persist" size={12.5} />
                      Persist
                    </Button>
                  {:else}
                    <Button
                      variant="secondary"
                      size="xs"
                      disabled={busy}
                      onclick={(e) => {
                        e.stopPropagation();
                        onopenmodal?.("edit", r, records);
                      }}
                    >
                      <Icon name="edit" size={12.5} />
                      {r.isAlias ? "Edit" : "Set IP"}
                    </Button>

                    {#if !r.isAlias}
                      <Button
                        variant="ghost"
                        size="xs"
                        disabled={busy || !r.ip}
                        title={r.ip
                          ? "Trigger Route53, webhook, and touch deliveries now"
                          : "Set an IP before syncing"}
                        onclick={(e) => handleSync(e, r)}
                      >
                        <Icon name="bolt" size={13} />
                        Sync
                      </Button>

                      <Button
                        variant="ghost"
                        size="xs"
                        disabled={busy}
                        title={r.hasToken ? "Rotate bearer token" : "Generate bearer token"}
                        onclick={(e) => handleRotateToken(e, r)}
                      >
                        <Icon name="key" size={13} />
                        {r.hasToken ? "Rotate" : "Token"}
                      </Button>

                      {#if r.hasToken}
                        <Button
                          variant="ghost"
                          size="xs"
                          icon
                          disabled={busy}
                          aria-label="Clear token for {r.iam}"
                          title="Remove token requirement"
                          onclick={(e) => handleClearToken(e, r)}
                        >
                          <Icon name="unlock" size={13} />
                        </Button>
                      {/if}
                    {/if}
                  {/if}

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
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

<style>
  .records-table-wrapper {
    container-type: inline-size;
  }

  .records-table {
    border-collapse: separate;
    border-spacing: 0;
  }

  .records-table thead {
    position: sticky;
    inset-block-start: 0;
    z-index: 1;
  }

  /* Responsive stacked card layout on narrow containers per modern-web-guidance `responsive-table` */
  @container (width < 680px) {
    .records-table,
    .records-table tbody,
    .records-table tr,
    .records-table th,
    .records-table td {
      display: block;
    }

    .records-table thead {
      display: none;
    }

    .records-table tbody tr {
      padding-block: 0.35rem;
    }

    .records-table tbody th {
      padding-bottom: 0.35rem;
    }

    .records-table tbody td {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 0.75rem;
      padding: 0.35rem 1rem;
      text-align: right;
    }

    .records-table tbody td::before {
      content: attr(data-col);
      font-size: 0.72rem;
      font-weight: 500;
      color: var(--muted-foreground);
      text-align: left;
      flex-shrink: 0;
    }
  }
</style>
