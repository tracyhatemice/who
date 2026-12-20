<script>
import CopyText from "../components/CopyText.svelte";
import Drawer from "../components/Drawer.svelte";
import Icon from "../components/Icon.svelte";
import Tag from "../components/Tag.svelte";
import {
  formatDateTime,
  formatRelative,
  toEpochMs,
} from "../lib/format.js";

let {
  entry = null,
  categoryTone = undefined,
  onclose = undefined,
} = $props();

let drawerOpen = $state(false);

$effect(() => {
  drawerOpen = Boolean(entry);
});

const tone = $derived(
  entry ? (categoryTone?.(entry.category) ?? "neutral") : "neutral",
);

const utcIso = $derived.by(() => {
  const ms = toEpochMs(entry?.createdAt);
  return ms ? new Date(ms).toISOString() : "—";
});

const localFormatted = $derived(
  entry ? formatDateTime(entry.createdAt) : "—",
);
</script>

<Drawer
  bind:open={drawerOpen}
  title={entry ? (entry.action || "Audit Event") : "Audit Event"}
  description={entry ? `Audit #${entry.id} · ${formatRelative(entry.createdAt)}` : ""}
  onclose={() => onclose?.()}
>
  {#snippet lead()}
    <span
      class="grid size-8 shrink-0 place-items-center rounded-lg bg-sidebar text-muted-foreground ring-1 ring-border"
    >
      <Icon name="shield" size={16} />
    </span>
  {/snippet}

  {#if entry}
    <div class="flex flex-col gap-4">
      <!-- Event Summary -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center gap-1.5">
          <Tag {tone}>{entry.category || "audit"}</Tag>
          {#if entry.action}
            <code class="font-mono text-xs text-muted-foreground">
              {entry.action}
            </code>
          {/if}
        </div>

        <p class="mt-3 text-sm font-medium leading-relaxed break-words text-foreground">
          {entry.summary}
        </p>

        {#if entry.target}
          <div class="mt-3 flex flex-col gap-1.5 border-t border-border pt-3">
            <span class="text-[11px] font-medium tracking-wide text-faint-foreground uppercase">
              Target
            </span>
            <CopyText wrap value={entry.target} label="Copy target" />
          </div>
        {/if}
      </section>

      <!-- Actor & Network -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <h2 class="pb-3 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
          Actor &amp; Network
        </h2>

        <dl class="flex flex-col gap-3.5 text-sm">
          {#if entry.actorEmail}
            <div class="flex flex-col gap-1">
              <dt class="text-xs font-medium text-muted-foreground">Actor Email</dt>
              <dd>
                <CopyText wrap value={entry.actorEmail} label="Copy actor email" />
              </dd>
            </div>
          {/if}

          {#if entry.actorSub}
            <div class="flex flex-col gap-1">
              <dt class="text-xs font-medium text-muted-foreground">Actor Subject (sub)</dt>
              <dd>
                <CopyText wrap value={entry.actorSub} label="Copy actor subject" />
              </dd>
            </div>
          {/if}

          {#if !entry.actorEmail && !entry.actorSub}
            <div class="flex flex-col gap-1">
              <dt class="text-xs font-medium text-muted-foreground">Actor</dt>
              <dd class="text-xs font-medium text-foreground">system</dd>
            </div>
          {/if}

          <div class="flex flex-col gap-1">
            <dt class="text-xs font-medium text-muted-foreground">Client IP</dt>
            <dd>
              {#if entry.ip}
                <CopyText wrap value={entry.ip} label="Copy client IP" />
              {:else}
                <span class="text-xs text-faint-foreground">—</span>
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
