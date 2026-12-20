<script>
import { untrack } from "svelte";
import Button from "../components/Button.svelte";
import Empty from "../components/Empty.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Tag from "../components/Tag.svelte";
import { getOverview } from "../lib/api.js";
import {
  deliveryKindLabel,
  deliveryStatusLabel,
  formatBucketTime,
  formatDateTime,
  formatNumber,
  formatRelative,
} from "../lib/format.js";
import { app, navigate, openRecordDrawer } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";
import DeliveryDrawer from "./DeliveryDrawer.svelte";

let data = $state(null);
let loading = $state(true);
let refreshing = $state(false);
let loadError = $state("");
let activeBucketIdx = $state(null);
let selectedDeliveryId = $state(null);

const selectedDelivery = $derived(
  (data?.recentErrors ?? []).find((e) => e.id === selectedDeliveryId) ?? null,
);

let reqSeq = 0;

async function load(isManual = false) {
  const seq = ++reqSeq;
  if (isManual) refreshing = true;
  else if (!data) loading = true;

  try {
    const res = await getOverview();
    if (seq !== reqSeq) return;
    data = res;
    if (
      selectedDeliveryId !== null &&
      !(res?.recentErrors ?? []).some((e) => e.id === selectedDeliveryId)
    ) {
      selectedDeliveryId = null;
    }
    loadError = "";
  } catch (err) {
    if (seq !== reqSeq) return;
    loadError = err?.message || "Failed to load overview metrics.";
    if (isManual) toast.error("Failed to refresh overview", loadError);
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

const totalTraffic24h = $derived(
  (data?.iamHits24h ?? 0) +
    (data?.whoisHits24h ?? 0) +
    (data?.whoamiHits24h ?? 0),
);

const totalRules = $derived(
  (data?.ddnsCount ?? 0) +
    (data?.webhookCount ?? 0) +
    (data?.touchCount ?? 0),
);

const buckets = $derived(data?.trafficBuckets ?? []);

const maxBucketTotal = $derived.by(() => {
  let max = 1;
  for (const b of buckets) {
    const sum = (b.iam ?? 0) + (b.whois ?? 0) + (b.whoami ?? 0);
    if (sum > max) max = sum;
  }
  return max;
});

const inspectedBucket = $derived(
  activeBucketIdx != null ? buckets[activeBucketIdx] ?? null : null,
);

function openCreateRecord() {
  app.createRecordOpen = true;
  navigate("records");
}
</script>

<PageHeader
  title="Overview"
  description="Real-time record status, 24-hour request volume, and side-effect health."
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
    <Button variant="primary" size="sm" onclick={openCreateRecord}>
      <Icon name="plus" size={14} />
      New Record
    </Button>
  {/snippet}
</PageHeader>

<div class="flex flex-col gap-5 px-4 pt-4 pb-8 md:px-6">
  {#if loading && !data}
    <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4" aria-busy="true">
      {#each [1, 2, 3, 4] as idx (idx)}
        <div class="h-28 rounded-xl border border-border bg-card p-4 shadow-panel">
          <div class="h-3.5 w-24 rounded bg-muted"></div>
          <div class="mt-4 h-7 w-16 rounded bg-muted"></div>
          <div class="mt-3 h-3 w-36 rounded bg-muted"></div>
        </div>
      {/each}
    </div>
  {:else if loadError && !data}
    <div class="rounded-xl border border-border bg-card shadow-panel">
      <Empty icon="alert" title="Couldn't load overview">
        {loadError}
        {#snippet action()}
          <Button onclick={() => load(true)}>Retry</Button>
        {/snippet}
      </Empty>
    </div>
  {:else if data}
    <!-- 4 KPI Cards -->
    <section
      aria-label="Key metrics"
      class="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4"
    >
      <!-- Managed Records -->
      <button
        type="button"
        onclick={() => navigate("records")}
        class="group flex min-w-0 flex-col justify-between rounded-xl border border-border bg-card p-4 text-left shadow-panel transition-colors hover:border-input focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <div class="flex w-full items-center justify-between gap-2">
          <span class="text-xs font-medium text-muted-foreground">
            Managed Records
          </span>
          <Icon
            name="globe"
            size={15}
            class="text-faint-foreground transition-colors group-hover:text-foreground"
          />
        </div>
        <div class="mt-2.5 text-2xl font-semibold tracking-tight tabular-nums text-foreground">
          {formatNumber(data.totalRecords)}
        </div>
        <div class="mt-2 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground tabular-nums">
          <span>{formatNumber(data.aliasCount)} aliases</span>
          <span aria-hidden="true">·</span>
          {#if data.ephemeralCount > 0}
            <span class="font-medium text-[var(--badge-amber-fg)]">
              {formatNumber(data.ephemeralCount)} ephemeral
            </span>
          {:else}
            <span>0 ephemeral</span>
          {/if}
        </div>
      </button>

      <!-- 24h IP Changes -->
      <button
        type="button"
        onclick={() => navigate({ view: "history", query: { range: "24h" } })}
        class="group flex min-w-0 flex-col justify-between rounded-xl border border-border bg-card p-4 text-left shadow-panel transition-colors hover:border-input focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <div class="flex w-full items-center justify-between gap-2">
          <span class="text-xs font-medium text-muted-foreground">
            24h IP Changes
          </span>
          <Icon
            name="history"
            size={15}
            class="text-faint-foreground transition-colors group-hover:text-foreground"
          />
        </div>
        <div class="mt-2.5 text-2xl font-semibold tracking-tight tabular-nums text-foreground">
          {formatNumber(data.changes24h)}
        </div>
        <div
          class="mt-2 flex w-full min-w-0 items-center gap-1 text-xs text-muted-foreground tabular-nums"
          title={data.recentChanges?.length
            ? `Latest: ${data.recentChanges[0].iam} · ${formatDateTime(data.recentChanges[0].createdAt)}`
            : undefined}
        >
          {#if data.recentChanges?.length}
            <span class="shrink-0">Latest:</span>
            <span class="min-w-0 truncate font-mono text-foreground">{data.recentChanges[0].iam}</span>
            <span class="shrink-0">· {formatRelative(data.recentChanges[0].createdAt)}</span>
          {:else}
            <span class="truncate">No IP transitions recorded yet</span>
          {/if}
        </div>
      </button>

      <!-- DDNS Health -->
      <button
        type="button"
        onclick={() => navigate("ddns")}
        class="group flex min-w-0 flex-col justify-between rounded-xl border border-border bg-card p-4 text-left shadow-panel transition-colors hover:border-input focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <div class="flex w-full items-center justify-between gap-2">
          <span class="text-xs font-medium text-muted-foreground">
            DDNS Health
          </span>
          {#if data.deliveryErrors24h > 0}
            <Tag tone="danger" dot>{formatNumber(data.deliveryErrors24h)} errors</Tag>
          {:else if totalRules > 0}
            <Tag tone="success" dot>Healthy</Tag>
          {:else}
            <Tag tone="neutral">Idle</Tag>
          {/if}
        </div>
        <div class="mt-2.5 text-2xl font-semibold tracking-tight tabular-nums text-foreground">
          {formatNumber(totalRules)}
          <span class="text-xs font-normal text-muted-foreground">
            {totalRules === 1 ? "rule" : "rules"}
          </span>
        </div>
        <div
          class="mt-2 w-full min-w-0 truncate text-xs text-muted-foreground tabular-nums"
          title="{formatNumber(data.ddnsCount)} DDNS · {formatNumber(data.webhookCount)} webhooks · {formatNumber(data.touchCount)} touch"
        >
          {formatNumber(data.ddnsCount)} DDNS · {formatNumber(data.webhookCount)} webhooks · {formatNumber(data.touchCount)} touch
        </div>
      </button>

      <!-- 24h Traffic -->
      <button
        type="button"
        onclick={() => navigate("access")}
        class="group flex min-w-0 flex-col justify-between rounded-xl border border-border bg-card p-4 text-left shadow-panel transition-colors hover:border-input focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <div class="flex w-full items-center justify-between gap-2">
          <span class="text-xs font-medium text-muted-foreground">
            24h Traffic
          </span>
          <Icon
            name="activity"
            size={15}
            class="text-faint-foreground transition-colors group-hover:text-foreground"
          />
        </div>
        <div class="mt-2.5 text-2xl font-semibold tracking-tight tabular-nums text-foreground">
          {formatNumber(totalTraffic24h)}
        </div>
        <div
          class="mt-2 w-full min-w-0 truncate text-xs text-muted-foreground tabular-nums"
          title="{formatNumber(data.iamHits24h)} /iam · {formatNumber(data.whoisHits24h)} /whois · {formatNumber(data.whoamiHits24h)} /whoami"
        >
          {formatNumber(data.iamHits24h)} /iam · {formatNumber(data.whoisHits24h)} /whois · {formatNumber(data.whoamiHits24h)} /whoami
        </div>
      </button>
    </section>

    <!-- 24h Traffic Bar Strip -->
    <section
      aria-label="24-hour request volume"
      class="rounded-xl border border-border bg-card p-4 shadow-panel"
    >
      <div class="flex flex-col gap-2 pb-3 sm:flex-row sm:items-center sm:justify-between">
        <div class="min-w-0">
          <h2 class="text-sm font-semibold text-foreground">
            24-Hour Request Strip
          </h2>
          <p class="text-xs text-muted-foreground tabular-nums">
            {#if inspectedBucket}
              <span class="font-mono text-foreground">
                {formatBucketTime(inspectedBucket.bucketStartMs)}
              </span>
              — {formatNumber(inspectedBucket.iam)} /iam · {formatNumber(inspectedBucket.whois)} /whois · {formatNumber(inspectedBucket.whoami)} /whoami
            {:else}
              Hover or focus a time bucket to inspect hourly breakdown
            {/if}
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-3 text-xs text-muted-foreground tabular-nums">
          <span class="inline-flex items-center gap-1.5">
            <span class="size-2 rounded-xs bg-[var(--chart-1)]"></span>
            /iam ({formatNumber(data.iamHits24h)})
          </span>
          <span class="inline-flex items-center gap-1.5">
            <span class="size-2 rounded-xs bg-[var(--chart-2)]"></span>
            /whois ({formatNumber(data.whoisHits24h)})
          </span>
          <span class="inline-flex items-center gap-1.5">
            <span class="size-2 rounded-xs bg-[var(--chart-3)]"></span>
            /whoami ({formatNumber(data.whoamiHits24h)})
          </span>
        </div>
      </div>

      {#if buckets.length === 0}
        <div class="flex h-24 items-center justify-center rounded-lg border border-dashed border-border text-xs text-muted-foreground">
          No traffic buckets recorded in the last 24 hours.
        </div>
      {:else}
        <div
          class="flex h-24 items-end gap-[3px] pt-2"
          onmouseleave={() => (activeBucketIdx = null)}
          role="group"
          aria-label="Hourly request buckets"
        >
          {#each buckets as b, idx (b.bucketStartMs ?? idx)}
            {@const total = (b.iam ?? 0) + (b.whois ?? 0) + (b.whoami ?? 0)}
            {@const iamPct = total > 0 ? ((b.iam ?? 0) / maxBucketTotal) * 100 : 0}
            {@const whoisPct = total > 0 ? ((b.whois ?? 0) / maxBucketTotal) * 100 : 0}
            {@const whoamiPct = total > 0 ? ((b.whoami ?? 0) / maxBucketTotal) * 100 : 0}
            <button
              type="button"
              aria-label="{formatBucketTime(b.bucketStartMs)}: {total} requests"
              onmouseenter={() => (activeBucketIdx = idx)}
              onfocus={() => (activeBucketIdx = idx)}
              onblur={() => (activeBucketIdx = null)}
              class="group/bar relative flex h-full min-w-0 flex-1 flex-col justify-end gap-px rounded-xs outline-none focus-visible:ring-1 focus-visible:ring-ring"
            >
              {#if total === 0}
                <span class="h-1 w-full rounded-xs bg-muted/80 group-hover/bar:bg-input"></span>
              {:else}
                {#if whoamiPct > 0}
                  <span
                    class="w-full rounded-t-[2px] bg-[var(--chart-3)] transition-opacity group-hover/bar:opacity-90"
                    style:height="{Math.max(3, whoamiPct)}%"
                  ></span>
                {/if}
                {#if whoisPct > 0}
                  <span
                    class="w-full bg-[var(--chart-2)] transition-opacity group-hover/bar:opacity-90"
                    style:height="{Math.max(3, whoisPct)}%"
                  ></span>
                {/if}
                {#if iamPct > 0}
                  <span
                    class="w-full rounded-b-[2px] bg-[var(--chart-1)] transition-opacity group-hover/bar:opacity-90"
                    style:height="{Math.max(4, iamPct)}%"
                  ></span>
                {/if}
              {/if}
            </button>
          {/each}
        </div>
      {/if}
    </section>

    <!-- Lower Grid: Recent IP Transitions & Recent Delivery Failures -->
    <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
      <!-- Recent IP Transitions -->
      <section class="flex min-w-0 flex-col overflow-hidden rounded-xl border border-border bg-card shadow-panel">
        <div class="flex items-start justify-between gap-2 border-b border-border px-4 py-3">
          <div class="min-w-0 flex-1">
            <h2 class="text-sm font-semibold text-foreground">
              Recent IP Transitions
            </h2>
            <p class="mt-0.5 text-xs text-muted-foreground">
              Select a transition to inspect full record &amp; delivery history
            </p>
          </div>
          <Button variant="ghost" size="xs" class="shrink-0" onclick={() => navigate("history")}>
            All history
            <Icon name="chevron-right" size={13} />
          </Button>
        </div>

        {#if !data.recentChanges?.length}
          <Empty icon="clock" title="No IP changes yet">
            Incoming <code class="font-mono text-xs">/iam/&#123;name&#125;</code> updates that change a host's IP will appear here.
          </Empty>
        {:else}
          <ul class="divide-y divide-border">
            {#each data.recentChanges as change (change.id)}
              {@const errCount = (change.deliveries ?? []).filter((d) => d.status === "error").length}
              {@const okCount = (change.deliveries ?? []).filter((d) => d.status === "ok").length}
              <li class="min-w-0">
                <button
                  type="button"
                  onclick={() => openRecordDrawer(change.iam)}
                  class="flex w-full flex-col gap-1.5 px-4 py-3 text-left transition-colors hover:bg-muted/55 focus-visible:bg-muted/55 focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:ring-inset"
                >
                  <div class="flex w-full min-w-0 items-center justify-between gap-2.5">
                    <span
                      class="min-w-0 flex-1 truncate font-mono text-xs font-semibold text-foreground"
                      title={change.iam}
                    >
                      {change.iam}
                    </span>

                    <div class="flex shrink-0 items-center justify-end gap-1.5">
                      <Tag tone="outline">{change.source || "iam"}</Tag>
                      {#if errCount > 0}
                        <Tag tone="danger" dot class="tabular-nums">{errCount} failed</Tag>
                      {:else if okCount > 0}
                        <Tag tone="success" class="tabular-nums">{okCount} delivered</Tag>
                      {/if}
                    </div>
                  </div>

                  <div class="flex w-full min-w-0 items-center justify-between gap-2.5">
                    <div
                      class="flex min-w-0 flex-1 flex-nowrap items-center gap-1.5 font-mono text-xs tabular-nums"
                      title="{change.oldIp || 'unset'} → {change.newIp || 'cleared'}"
                    >
                      <span
                        class="{change.oldIp ? 'max-w-[46%]' : 'shrink-0'} min-w-0 truncate rounded bg-muted px-1.5 py-0.5 text-muted-foreground"
                      >
                        {change.oldIp || "unset"}
                      </span>
                      <Icon name="arrow-right" size={12} class="shrink-0 text-faint-foreground" />
                      <span
                        class="min-w-0 truncate rounded bg-sidebar px-1.5 py-0.5 font-semibold text-foreground ring-1 ring-inset ring-border"
                      >
                        {change.newIp || "cleared"}
                      </span>
                    </div>

                    <span
                      class="shrink-0 text-right text-xs tabular-nums text-muted-foreground"
                      title={formatDateTime(change.createdAt)}
                    >
                      {formatRelative(change.createdAt)}
                    </span>
                  </div>
                </button>
              </li>
            {/each}
          </ul>
        {/if}
      </section>

      <!-- Recent Delivery Failures -->
      <section class="flex min-w-0 flex-col overflow-hidden rounded-xl border border-border bg-card shadow-panel">
        <div class="flex items-start justify-between gap-2 border-b border-border px-4 py-3">
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-2">
              <h2 class="text-sm font-semibold text-foreground">
                Recent Delivery Failures
              </h2>
              {#if data.deliveryErrors24h > 0}
                <Tag tone="danger" class="tabular-nums">{formatNumber(data.deliveryErrors24h)} in 24h</Tag>
              {/if}
            </div>
            <p class="mt-0.5 text-xs text-muted-foreground">
              Select a failure to inspect target, error details, and delivery context
            </p>
          </div>
          <Button
            variant="ghost"
            size="xs"
            class="shrink-0"
            onclick={() => navigate({ view: "deliveries", query: { status: "error" } })}
          >
            All failures
            <Icon name="chevron-right" size={13} />
          </Button>
        </div>

        {#if !data.recentErrors?.length}
          <Empty icon="shield" title="Zero delivery failures">
            All DDNS updates, webhooks, and touch-file writes succeeded cleanly.
          </Empty>
        {:else}
          <ul class="divide-y divide-border">
            {#each data.recentErrors as err (err.id)}
              <li class="min-w-0">
                <button
                  type="button"
                  onclick={() => (selectedDeliveryId = err.id)}
                  class="flex w-full flex-col gap-1 px-4 py-3 text-left transition-colors hover:bg-muted/55 focus-visible:bg-muted/55 focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:ring-inset"
                >
                  <div class="flex w-full min-w-0 items-center justify-between gap-2.5">
                    <span
                      class="min-w-0 flex-1 truncate font-mono text-xs font-semibold text-foreground"
                      title={err.iam}
                    >
                      {err.iam}
                    </span>

                    <Tag tone="danger" dot class="shrink-0 tabular-nums">
                      {deliveryStatusLabel(err)}
                    </Tag>
                  </div>

                  <div class="flex w-full min-w-0 items-center justify-between gap-2.5">
                    <div class="flex min-w-0 flex-1 flex-nowrap items-center gap-1.5" title={err.target}>
                      <Tag tone="neutral" class="shrink-0">{deliveryKindLabel(err.kind)}</Tag>
                      <span class="min-w-0 truncate font-mono text-xs text-muted-foreground">
                        {err.target}
                      </span>
                    </div>

                    <span
                      class="shrink-0 text-right text-xs tabular-nums text-muted-foreground"
                      title={formatDateTime(err.createdAt)}
                    >
                      {formatRelative(err.createdAt)}
                    </span>
                  </div>

                  {#if err.error}
                    <div
                      class="w-full min-w-0 truncate font-mono text-[11px] text-[var(--badge-red-fg)]"
                      title={err.error}
                    >
                      {err.error}
                    </div>
                  {/if}
                </button>
              </li>
            {/each}
          </ul>
        {/if}
      </section>
    </div>
  {/if}
</div>

<DeliveryDrawer
  entry={selectedDelivery}
  onclose={() => (selectedDeliveryId = null)}
/>
