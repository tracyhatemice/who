<script>
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Drawer from "../components/Drawer.svelte";
import Icon from "../components/Icon.svelte";
import Tag from "../components/Tag.svelte";
import {
  formatDateTime,
  formatDurationUs,
  formatNumber,
  formatRelative,
  toEpochMs,
} from "../lib/format.js";
import { openRecordDrawer } from "../lib/state.svelte.js";

let {
  entry = null,
  onclose = undefined,
} = $props();

let drawerOpen = $state(false);

$effect(() => {
  drawerOpen = Boolean(entry);
});

const statusTone = $derived.by(() => {
  const code = entry?.statusCode ?? 0;
  if (code >= 500) return "danger";
  if (code >= 400) return "warning";
  return "success";
});

const utcIso = $derived.by(() => {
  const ms = toEpochMs(entry?.createdAt);
  return ms ? new Date(ms).toISOString() : "—";
});

const localFormatted = $derived(
  entry ? formatDateTime(entry.createdAt) : "—",
);

const resultIps = $derived(
  entry?.resultIp
    ? String(entry.resultIp)
        .split(/[\r\n,]+/)
        .map((s) => s.trim())
        .filter(Boolean)
    : [],
);

function inspectIamRecord() {
  if (!entry?.iam) return;
  const targetIam = entry.iam;
  onclose?.();
  openRecordDrawer(targetIam);
}
</script>

<Drawer
  bind:open={drawerOpen}
  title={entry ? `${entry.method} ${entry.path}` : "Request Details"}
  description={entry ? `Access log #${entry.id} · ${formatRelative(entry.createdAt)}` : ""}
  onclose={() => onclose?.()}
>
  {#snippet lead()}
    <span
      class="grid size-8 shrink-0 place-items-center rounded-lg bg-sidebar text-muted-foreground ring-1 ring-border"
    >
      <Icon name="activity" size={16} />
    </span>
  {/snippet}

  {#snippet actions()}
    {#if entry?.iam}
      <Button variant="secondary" size="xs" onclick={inspectIamRecord}>
        <Icon name="globe" size={13} />
        Record History
      </Button>
    {/if}
  {/snippet}

  {#if entry}
    <div class="flex flex-col gap-4">
      <!-- Status & Summary Badges -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <Tag tone={statusTone} dot class="font-mono tabular-nums">
              HTTP {entry.statusCode}
            </Tag>
            <Tag tone="outline" class="font-mono">
              {entry.kind}
            </Tag>
            {#if entry.changed}
              <Tag tone="brand" dot>IP Changed</Tag>
            {:else if entry.kind === "iam"}
              <Tag tone="neutral">IP Unchanged</Tag>
            {/if}
          </div>

          <span class="font-mono text-xs tabular-nums text-muted-foreground">
            {formatDurationUs(entry.durationUs)} ({formatNumber(entry.durationUs)} µs)
          </span>
        </div>

        <div class="mt-3 flex flex-col gap-1.5">
          <span class="text-[11px] font-medium tracking-wide text-faint-foreground uppercase">
            Request Path
          </span>
          <CopyText wrap value={`${entry.method} ${entry.path}`} label="Copy request path" />
        </div>
      </section>

      <!-- Network & Identity Metadata -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <h2 class="pb-3 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
          Client &amp; Resolution Metadata
        </h2>

        <dl class="flex flex-col gap-3.5 text-sm">
          {#if entry.iam}
            <div class="flex flex-col gap-1">
              <dt class="text-xs font-medium text-muted-foreground">IAM Name</dt>
              <dd class="flex items-center gap-2">
                <CopyText wrap value={entry.iam} label="Copy IAM name" />
              </dd>
            </div>
          {/if}

          <div class="flex flex-col gap-1">
            <dt class="text-xs font-medium text-muted-foreground">Detected Client IP</dt>
            <dd>
              {#if entry.clientIp}
                <CopyText wrap value={entry.clientIp} label="Copy client IP" />
              {:else}
                <span class="text-xs text-faint-foreground">—</span>
              {/if}
            </dd>
          </div>

          <div class="flex flex-col gap-1">
            <dt class="text-xs font-medium text-muted-foreground">
              Result / Registered IP{resultIps.length > 1 ? "s" : ""}
            </dt>
            <dd class="flex flex-col gap-1.5">
              {#if resultIps.length > 0}
                {#each resultIps as addr, idx (`${idx}:${addr}`)}
                  <CopyText wrap value={addr} label="Copy result IP" />
                {/each}
              {:else}
                <span class="rounded-lg border border-dashed border-border px-3 py-2 text-xs text-muted-foreground">
                  No IP returned or registered on this request.
                </span>
              {/if}
            </dd>
          </div>

          <div class="flex flex-col gap-1">
            <dt class="text-xs font-medium text-muted-foreground">User-Agent</dt>
            <dd>
              {#if entry.userAgent}
                <div class="rounded-lg border border-border bg-sidebar/65 px-3 py-2 font-mono text-xs leading-relaxed break-all text-foreground">
                  {entry.userAgent}
                </div>
              {:else}
                <span class="text-xs text-faint-foreground">Empty User-Agent header</span>
              {/if}
            </dd>
          </div>
        </dl>
      </section>

      <!-- Exact Timestamps (UTC + Local) -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <h2 class="pb-3 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
          Timestamps
        </h2>

        <dl class="grid grid-cols-1 gap-3 text-xs tabular-nums sm:grid-cols-2">
          <div class="flex flex-col gap-1 rounded-lg border border-border bg-sidebar/55 p-2.5">
            <dt class="text-[11px] font-medium text-muted-foreground">UTC (ISO 8601)</dt>
            <dd>
              <CopyText inline value={utcIso} label="Copy UTC timestamp" class="-ms-1.5" />
            </dd>
          </div>

          <div class="flex flex-col gap-1 rounded-lg border border-border bg-sidebar/55 p-2.5">
            <dt class="text-[11px] font-medium text-muted-foreground">Local Time</dt>
            <dd>
              <CopyText inline value={localFormatted} label="Copy local timestamp" class="-ms-1.5" />
            </dd>
          </div>
        </dl>
      </section>
    </div>
  {/if}
</Drawer>
