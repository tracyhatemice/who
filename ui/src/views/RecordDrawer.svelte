<script>
import { untrack } from "svelte";
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Drawer from "../components/Drawer.svelte";
import Empty from "../components/Empty.svelte";
import Icon from "../components/Icon.svelte";
import Pagination from "../components/Pagination.svelte";
import Tag from "../components/Tag.svelte";
import {
  clearRecordToken,
  getRecordHistory,
  listRecords,
  persistRecord,
  rotateRecordToken,
  syncRecord,
} from "../lib/api.js";
import {
  deliveryKindLabel,
  deliveryStatusLabel,
  formatDateTime,
  formatRelative,
  recordBadges,
} from "../lib/format.js";
import { app, bumpDataVersion, openRecordDrawer } from "../lib/state.svelte.js";
import { confirmDialog, toast } from "../lib/toast.svelte.js";

let {
  iam = null,
  onclose = undefined,
  onedit = undefined,
  ontokenrevealed = undefined,
} = $props();

let drawerOpen = $state(false);
let record = $state(null);
let history = $state([]);
let page = $state(1);
let pageSize = $state(20);
let total = $state(0);
let loading = $state(false);
let loadingHistory = $state(false);
let syncing = $state(false);
let persisting = $state(false);
let rotating = $state(false);
let loadError = $state("");

let fetchSeq = 0;
let lastLoadedIam = null;

$effect(() => {
  drawerOpen = Boolean(iam);
});

$effect(() => {
  const target = iam;
  app.dataVersion;
  if (!target) {
    ++fetchSeq;
    lastLoadedIam = null;
    record = null;
    history = [];
    total = 0;
    page = 1;
    loading = false;
    loadingHistory = false;
    loadError = "";
    return;
  }
  const iamChanged = target !== lastLoadedIam;
  lastLoadedIam = target;
  const targetPage = iamChanged ? 1 : untrack(() => page);
  if (iamChanged) {
    page = 1;
    history = [];
    total = 0;
  }
  untrack(() => loadDrawerData(target, targetPage, pageSize));
});

async function loadDrawerData(targetIam, targetPage = page, targetPageSize = pageSize) {
  const seq = ++fetchSeq;
  loading = true;
  loadingHistory = false;
  loadError = "";

  try {
    const [recordsRes, historyRes] = await Promise.all([
      listRecords(),
      getRecordHistory(targetIam, { page: targetPage, pageSize: targetPageSize }),
    ]);
    if (seq !== fetchSeq) return;
    record = (recordsRes?.items ?? []).find((r) => r.iam === targetIam) ?? null;
    const nextItems = historyRes?.items ?? [];
    history = nextItems;
    total = historyRes?.total ?? nextItems.length;
    page = historyRes?.page || targetPage;
    pageSize = historyRes?.pageSize || targetPageSize;
  } catch (err) {
    if (seq !== fetchSeq) return;
    loadError = err?.message || "Failed to load record history.";
  } finally {
    if (seq === fetchSeq) {
      loading = false;
      loadingHistory = false;
    }
  }
}

async function loadHistoryPage(targetIam, targetPage, targetPageSize) {
  const seq = ++fetchSeq;
  loading = false;
  loadingHistory = true;
  try {
    const res = await getRecordHistory(targetIam, {
      page: targetPage,
      pageSize: targetPageSize,
    });
    if (seq !== fetchSeq) return;
    const nextItems = res?.items ?? [];
    history = nextItems;
    total = res?.total ?? nextItems.length;
    page = res?.page || targetPage;
    pageSize = res?.pageSize || targetPageSize;
    loadError = "";
  } catch (err) {
    if (seq !== fetchSeq) return;
    toast.error("Couldn't load history page", err?.message);
  } finally {
    if (seq === fetchSeq) {
      loading = false;
      loadingHistory = false;
    }
  }
}

function handlePageChange(nextPage) {
  page = nextPage;
  if (iam) loadHistoryPage(iam, nextPage, pageSize);
}

function handlePageSizeChange(nextSize) {
  pageSize = nextSize;
  page = 1;
  if (iam) loadHistoryPage(iam, 1, nextSize);
}

async function handlePersist() {
  if (!iam || persisting) return;
  persisting = true;
  try {
    await persistRecord(iam);
    toast.success(`Persisted ${iam} to SQLite`);
    bumpDataVersion();
  } catch (err) {
    toast.error(`Failed to persist ${iam}`, err?.message);
  } finally {
    persisting = false;
  }
}

async function handleSync() {
  if (!iam || syncing) return;
  syncing = true;
  try {
    const res = await syncRecord(iam);
    toast.success(
      `Triggered side effects for ${iam}`,
      res?.ip ? `Dispatched with IP ${res.ip}` : "",
    );
    // Allow async DDNS/Webhook/Touch goroutines a brief moment to settle in SQLite
    setTimeout(() => {
      bumpDataVersion();
    }, 350);
  } catch (err) {
    toast.error(`Sync failed for ${iam}`, err?.message);
  } finally {
    syncing = false;
  }
}

async function handleRotateToken() {
  if (!iam || rotating) return;
  if (record?.hasToken) {
    const ok = await confirmDialog({
      title: `Rotate bearer token for ${iam}?`,
      description:
        "Any scripts or routers currently authenticating with the existing token will be rejected until updated.",
      confirmText: "Rotate Token",
      danger: true,
    });
    if (!ok) return;
  }
  rotating = true;
  try {
    const res = await rotateRecordToken(iam);
    bumpDataVersion();
    ontokenrevealed?.({ iam, token: res.token });
  } catch (err) {
    toast.error("Failed to rotate token", err?.message);
  } finally {
    rotating = false;
  }
}

async function handleClearToken() {
  if (!iam || rotating) return;
  const ok = await confirmDialog({
    title: `Remove token protection from ${iam}?`,
    description:
      "Public /iam/" +
      iam +
      " updates will no longer require a bearer token.",
    confirmText: "Clear Token",
    danger: true,
  });
  if (!ok) return;
  rotating = true;
  try {
    await clearRecordToken(iam);
    toast.success(`Cleared token on ${iam}`);
    bumpDataVersion();
  } catch (err) {
    toast.error("Failed to clear token", err?.message);
  } finally {
    rotating = false;
  }
}

const subtitle = $derived.by(() => {
  if (!record) return "DNS / IP Change & Delivery History";
  if (record.isAlias) {
    const n = record.alias?.length ?? 0;
    return `Alias group · ${n} ${n === 1 ? "member" : "members"}`;
  }
  if (record.ephemeral) return "Ephemeral in-memory record";
  return "Persisted IAM record";
});
</script>

<Drawer
  bind:open={drawerOpen}
  title={iam || "Record"}
  description={subtitle}
  onclose={() => onclose?.()}
>
  {#snippet lead()}
    <span
      class="grid size-8 shrink-0 place-items-center rounded-lg bg-sidebar text-muted-foreground ring-1 ring-border"
    >
      <Icon name={record?.isAlias ? "layers" : "globe"} size={16} />
    </span>
  {/snippet}

  {#snippet actions()}
    {#if record?.ephemeral}
      <Button
        variant="primary"
        size="xs"
        leadingIcon="persist"
        iconSize={13}
        loading={persisting}
        onclick={handlePersist}
      >
        Persist
      </Button>
    {:else if record}
      {#if !record.isAlias && record.ip}
        <Button
          variant="secondary"
          size="xs"
          leadingIcon="bolt"
          iconSize={13}
          loading={syncing}
          onclick={handleSync}
          title="Re-trigger DDNS, webhook, and touch-file side effects"
        >
          Sync Now
        </Button>
      {/if}
      <Button
        variant="secondary"
        size="xs"
        onclick={() => onedit?.(record)}
      >
        <Icon name="edit" size={13} />
        Edit
      </Button>
    {/if}
  {/snippet}

  <div class="flex flex-col gap-5">
    <!-- Record Summary Card -->
    {#if record}
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            {#each recordBadges(record) as b (b.label)}
              <Tag tone={b.tone} dot={Boolean(b.dot)}>{b.label}</Tag>
            {/each}
            {#if !record.isAlias && !record.ephemeral}
              {#if record.hasToken}
                <Tag tone="brand" dot>Token Protected</Tag>
              {:else}
                <Tag tone="neutral">Open /iam</Tag>
              {/if}
            {/if}
          </div>

          <span
            class="text-xs tabular-nums text-muted-foreground"
            title={formatDateTime(record.lastUpdate)}
          >
            Updated {formatRelative(record.lastUpdate)}
          </span>
        </div>

        <!-- Current IPs -->
        <div class="mt-3 flex flex-col gap-1.5">
          <div class="text-[11px] font-medium tracking-wide text-faint-foreground uppercase">
            {record.isAlias ? "Resolved Member IPs" : "Current IP"}
          </div>
          {#if record.ips?.length}
            <div class="flex flex-col gap-1.5">
              {#each record.ips as addr, idx (`${idx}:${addr}`)}
                <CopyText value={addr} label="Copy IP" />
              {/each}
            </div>
          {:else}
            <div class="rounded-lg border border-dashed border-border px-3 py-2 text-xs text-muted-foreground">
              No IP address currently assigned.
            </div>
          {/if}
        </div>

        <!-- Alias Members -->
        {#if record.isAlias && record.alias?.length}
          <div class="mt-3 border-t border-border pt-3">
            <div class="pb-1.5 text-[11px] font-medium tracking-wide text-faint-foreground uppercase">
              Alias Members
            </div>
            <div class="flex flex-wrap gap-1.5">
              {#each record.alias as member (member)}
                <button
                  type="button"
                  onclick={() => openRecordDrawer(member)}
                  class="inline-flex items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-xs text-foreground transition-colors hover:bg-muted"
                >
                  {member}
                  <Icon name="arrow-right" size={11} class="text-faint-foreground" />
                </button>
              {/each}
            </div>
          </div>
        {/if}

        <!-- Side Effects & Token Controls -->
        <div class="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3 text-xs text-muted-foreground tabular-nums">
          <div class="flex flex-wrap items-center gap-2.5">
            <span>{record.ddnsCount ?? 0} DDNS</span>
            <span>·</span>
            <span>{record.webhookCount ?? 0} Webhooks</span>
            <span>·</span>
            <span>{record.touchCount ?? 0} Touch</span>
          </div>

          {#if !record.isAlias && !record.ephemeral}
            <div class="flex items-center gap-1.5">
              <Button
                variant="ghost"
                size="xs"
                leadingIcon="key"
                iconSize={12.5}
                loading={rotating}
                onclick={handleRotateToken}
              >
                {record.hasToken ? "Rotate Token" : "Add Token"}
              </Button>
              {#if record.hasToken}
                <Button
                  variant="danger-ghost"
                  size="xs"
                  disabled={rotating}
                  onclick={handleClearToken}
                >
                  Clear
                </Button>
              {/if}
            </div>
          {/if}
        </div>
      </section>
    {/if}

    <!-- Chronological DNS / IP Change & Delivery History -->
    <section class="flex flex-col gap-3">
      <div class="flex items-center justify-between gap-2">
        <h2 class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
          DNS / IP Change &amp; Delivery History
        </h2>
        <Button
          variant="ghost"
          size="xs"
          leadingIcon="refresh"
          iconSize={12.5}
          spinLeading
          loading={loading || loadingHistory}
          onclick={() => iam && loadDrawerData(iam, page, pageSize)}
        >
          Refresh
        </Button>
      </div>

      {#if loading && history.length === 0}
        <div class="flex flex-col gap-2.5" aria-busy="true">
          {#each [1, 2, 3] as k (k)}
            <div class="h-24 rounded-xl border border-border bg-card p-4">
              <div class="h-3.5 w-40 rounded bg-muted"></div>
              <div class="mt-3 h-3 w-56 rounded bg-muted"></div>
            </div>
          {/each}
        </div>
      {:else if loadError}
        <div class="rounded-xl border border-border bg-card">
          <Empty icon="alert" title="Couldn't load history">
            {loadError}
          </Empty>
        </div>
      {:else if history.length === 0}
        <div class="rounded-xl border border-border bg-card">
          <Empty icon="history" title="No IP transitions recorded">
            Changes from <code class="font-mono text-xs">/iam/{iam}</code>, admin edits, manual syncs, and backup imports appear here with their side-effect outcomes.
          </Empty>
        </div>
      {:else}
        <ol
          class="relative flex flex-col gap-3 transition-opacity {loadingHistory
            ? 'opacity-65'
            : ''}"
        >
          {#each history as item (item.id)}
            <li class="rounded-xl border border-border bg-card p-3.5 shadow-panel">
              <!-- Transition Header (2-row grid keeps timestamp pinned top-right even on alias members) -->
              <div class="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-2">
                <div class="flex min-w-0 flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                  {#if item.iam !== iam}
                    <button
                      type="button"
                      title="Inspect {item.iam}"
                      aria-label="Inspect member record {item.iam}"
                      onclick={() => openRecordDrawer(item.iam)}
                      class="inline-flex max-w-full rounded-[5px] outline-none transition-opacity hover:opacity-85 focus-visible:ring-2 focus-visible:ring-ring/60"
                    >
                      <Tag tone="warning" class="max-w-full truncate font-mono">
                        {item.iam}
                      </Tag>
                    </button>
                  {/if}
                  <Tag tone="outline">{item.source}</Tag>
                  {#if item.clientIp}
                    <span class="truncate font-mono text-[11.5px] tabular-nums">
                      Client: {item.clientIp}
                    </span>
                  {/if}
                </div>

                <div
                  class="shrink-0 text-right text-xs whitespace-nowrap tabular-nums text-muted-foreground"
                  title={formatDateTime(item.createdAt)}
                >
                  <div>{formatRelative(item.createdAt)}</div>
                  <div class="font-mono text-[10.5px] text-faint-foreground">
                    {formatDateTime(item.createdAt)}
                  </div>
                </div>

                <div class="col-span-full flex flex-wrap items-center gap-1.5 font-mono text-xs tabular-nums">
                  <span class="rounded bg-muted px-1.5 py-0.5 text-muted-foreground">
                    {item.oldIp || "unset"}
                  </span>
                  <Icon name="arrow-right" size={12.5} class="text-faint-foreground" />
                  {#if item.newIp}
                    <CopyText inline value={item.newIp} label="Copy new IP" class="bg-sidebar font-semibold" />
                  {:else}
                    <span class="rounded bg-muted px-1.5 py-0.5 text-muted-foreground">
                      cleared
                    </span>
                  {/if}
                </div>
              </div>

              <!-- Nested Side-Effect Deliveries -->
              {#if item.deliveries?.length}
                <div class="mt-3 flex flex-col gap-1.5 border-t border-border pt-2.5">
                  {#each item.deliveries as d (d.id)}
                    <div class="flex flex-col gap-1 rounded-lg border border-border bg-sidebar/60 px-2.5 py-2">
                      <div class="flex flex-wrap items-center justify-between gap-2">
                        <div class="flex min-w-0 items-center gap-1.5">
                          <Icon
                            name={d.kind === "ddns"
                              ? "globe"
                              : d.kind === "webhook"
                                ? "webhook"
                                : "file"}
                            size={13}
                            class="text-muted-foreground"
                          />
                          <span class="text-xs font-medium text-foreground">
                            {deliveryKindLabel(d.kind)}
                          </span>
                          <span class="truncate font-mono text-xs text-muted-foreground">
                            {d.target}
                          </span>
                        </div>

                        <Tag
                          tone={d.status === "ok" ? "success" : "danger"}
                          dot
                          class="tabular-nums"
                        >
                          {deliveryStatusLabel(d)}
                        </Tag>
                      </div>

                      {#if d.error}
                        <div class="rounded bg-[var(--badge-red-bg)] px-2 py-1 font-mono text-[11px] break-words text-[var(--badge-red-fg)]">
                          {d.error}
                        </div>
                      {/if}
                    </div>
                  {/each}
                </div>
              {/if}
            </li>
          {/each}
        </ol>

        {#if total > 0 || history.length > 0}
          <Pagination
            total={total || history.length}
            {page}
            {pageSize}
            pageSizes={[20, 50, 100]}
            compact
            onpagechange={handlePageChange}
            onpagesizechange={handlePageSizeChange}
          />
        {/if}
      {/if}
    </section>
  </div>
</Drawer>
