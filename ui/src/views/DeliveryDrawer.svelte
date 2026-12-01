<script module>
export function deliveryKindIcon(kind) {
  if (kind === "ddns") return "share";
  if (kind === "webhook") return "webhook";
  if (kind === "touch") return "file";
  return "bolt";
}

export function deliveryTriggerLabel(entry) {
  if (!entry || !(entry.historyId > 0)) return "Manual / Test";
  if (entry.source === "admin") return "Admin edit";
  if (entry.source === "sync") return "Manual sync";
  if (entry.source === "import") return "Backup import";
  return "IP change";
}
</script>

<script>
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Drawer from "../components/Drawer.svelte";
import Icon from "../components/Icon.svelte";
import Tag from "../components/Tag.svelte";
import {
  deliveryKindLabel,
  formatDateTime,
  formatDurationMs,
  formatNumber,
  formatRelative,
  toEpochMs,
} from "../lib/format.js";
import { openRecordDrawer } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

let {
  entry = null,
  onclose = undefined,
} = $props();

let drawerOpen = $state(false);
let copiedError = $state(false);
let copyTimer = null;

$effect(() => {
  drawerOpen = Boolean(entry);
  copiedError = false;
  clearTimeout(copyTimer);
});

$effect(() => () => clearTimeout(copyTimer));

const statusTone = $derived(entry?.status === "ok" ? "success" : "danger");

const statusBadgeText = $derived.by(() => {
  if (!entry) return "";
  if (entry.status === "ok") {
    return entry.httpStatus > 0 ? `HTTP ${entry.httpStatus} OK` : "OK";
  }
  return entry.httpStatus > 0 ? `HTTP ${entry.httpStatus} Error` : "Error";
});

const utcIso = $derived.by(() => {
  const ms = toEpochMs(entry?.createdAt);
  return ms ? new Date(ms).toISOString() : "—";
});

const localFormatted = $derived(
  entry ? formatDateTime(entry.createdAt) : "—",
);

function inspectIamRecord() {
  if (!entry?.iam) return;
  const targetIam = entry.iam;
  onclose?.();
  openRecordDrawer(targetIam);
}

async function copyError() {
  const value = entry?.error;
  if (!value) return;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
    } else {
      const ta = document.createElement("textarea");
      ta.value = value;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      document.execCommand("copy");
      ta.remove();
    }
    copiedError = true;
    clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copiedError = false;
    }, 1600);
  } catch {
    toast.error("Failed to copy error details");
  }
}
</script>

<Drawer
  bind:open={drawerOpen}
  title={entry ? `${deliveryKindLabel(entry.kind)} · ${entry.iam}` : "Delivery Details"}
  description={entry ? `Delivery #${entry.id} · ${formatRelative(entry.createdAt)}` : ""}
  onclose={() => onclose?.()}
>
  {#snippet lead()}
    <span
      class="grid size-8 shrink-0 place-items-center rounded-lg bg-sidebar text-muted-foreground ring-1 ring-border"
    >
      <Icon name={deliveryKindIcon(entry?.kind)} size={16} />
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
      <!-- Outcome & Timing -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <Tag tone={statusTone} dot class="font-mono tabular-nums">
              {statusBadgeText}
            </Tag>
            <Tag tone="outline">{deliveryKindLabel(entry.kind)}</Tag>
            <Tag tone={entry.historyId > 0 ? "outline" : "brand"}>
              {deliveryTriggerLabel(entry)}
            </Tag>
          </div>

          <span class="font-mono text-xs tabular-nums text-muted-foreground">
            {formatDurationMs(entry.durationMs)} ({formatNumber(entry.durationMs)} ms)
          </span>
        </div>

        <div class="mt-3 flex flex-col gap-1.5">
          <span class="text-[11px] font-medium tracking-wide text-faint-foreground uppercase">
            Target
          </span>
          {#if entry.target}
            <CopyText value={entry.target} label="Copy delivery target" />
          {:else}
            <span class="text-xs text-faint-foreground">—</span>
          {/if}
        </div>
      </section>

      <!-- Error Details -->
      {#if entry.status !== "ok" || entry.error}
        <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
          <div class="flex items-center justify-between gap-2 pb-2.5">
            <h2 class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
              Error Details
            </h2>
            {#if entry.error}
              <Button variant="ghost" size="xs" onclick={copyError}>
                <Icon name={copiedError ? "check" : "copy"} size={12.5} class={copiedError ? "text-success" : ""} />
                {copiedError ? "Copied" : "Copy"}
              </Button>
            {/if}
          </div>

          <div class="rounded-lg bg-[var(--badge-red-bg)] px-3 py-2 font-mono text-xs leading-relaxed break-all text-[var(--badge-red-fg)]">
            {entry.error || "Delivery failed without an error message."}
          </div>
        </section>
      {/if}

      <!-- Context & Trigger -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <h2 class="pb-3 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
          Context &amp; Trigger
        </h2>

        <dl class="flex flex-col gap-3.5 text-sm">
          {#if entry.iam}
            <div class="flex flex-col gap-1">
              <dt class="text-xs font-medium text-muted-foreground">IAM Name</dt>
              <dd>
                <CopyText value={entry.iam} label="Copy IAM name" />
              </dd>
            </div>
          {/if}

          {#if entry.historyId > 0}
            <div class="flex flex-col gap-1.5">
              <dt class="text-xs font-medium text-muted-foreground">Linked IP Transition</dt>
              <dd class="flex flex-col gap-2">
                <div class="flex flex-wrap items-center gap-1.5 font-mono text-xs tabular-nums">
                  <span class="rounded bg-muted px-1.5 py-0.5 text-muted-foreground">
                    {entry.oldIp || "unset"}
                  </span>
                  <Icon name="arrow-right" size={12.5} class="text-faint-foreground" />
                  {#if entry.newIp}
                    <CopyText inline value={entry.newIp} label="Copy new IP" class="bg-sidebar font-semibold" />
                  {:else}
                    <span class="rounded bg-muted px-1.5 py-0.5 text-muted-foreground">
                      cleared
                    </span>
                  {/if}
                </div>

                <div class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                  {#if entry.source}
                    <Tag tone="outline">{entry.source}</Tag>
                  {/if}
                  <span class="font-mono text-[11px] tabular-nums text-faint-foreground">
                    History #{entry.historyId}
                  </span>
                </div>
              </dd>
            </div>
          {:else}
            <div class="flex flex-col gap-1">
              <dt class="text-xs font-medium text-muted-foreground">Trigger</dt>
              <dd>
                <div class="rounded-lg border border-dashed border-border px-3 py-2 text-xs text-muted-foreground">
                  Standalone manual test / write (not linked to an IP transition).
                </div>
              </dd>
            </div>
          {/if}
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
