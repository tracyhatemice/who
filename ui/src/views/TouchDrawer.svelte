<script>
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Drawer from "../components/Drawer.svelte";
import Icon from "../components/Icon.svelte";
import Switch from "../components/Switch.svelte";
import Tag from "../components/Tag.svelte";
import { copyToClipboard } from "../lib/clipboard.js";
import {
  deliveryStatusLabel,
  formatDateTime,
  formatRelative,
} from "../lib/format.js";
import { openRecordDrawer } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

let {
  item = null,
  busy = false,
  writing = false,
  onclose = undefined,
  ontoggle = undefined,
  onwrite = undefined,
  onedit = undefined,
  ondelete = undefined,
} = $props();

let drawerOpen = $state(false);
let copiedJson = $state(false);
let copiedError = $state(false);
let jsonTimer = null;
let errTimer = null;

$effect(() => {
  drawerOpen = Boolean(item);
  copiedJson = false;
  copiedError = false;
  clearTimeout(jsonTimer);
  clearTimeout(errTimer);
});

$effect(() => () => {
  clearTimeout(jsonTimer);
  clearTimeout(errTimer);
});

const drawerTitle = $derived.by(() => {
  if (!item?.path) return "Touch File";
  const parts = String(item.path).split("/").filter(Boolean);
  return parts.at(-1) || item.path;
});

const formattedJson = $derived(
  item?.preview ? JSON.stringify(item.preview, null, 2) : "",
);

function inspectIamRecord() {
  if (!item?.iam) return;
  const targetIam = item.iam;
  onclose?.();
  openRecordDrawer(targetIam);
}

async function copyTextSafe(value, onDone, errMsg) {
  if (!value) return;
  try {
    const ok = await copyToClipboard(value);
    if (ok) onDone();
  } catch {
    toast.error(errMsg);
  }
}

function copyJson() {
  copyTextSafe(
    formattedJson,
    () => {
      copiedJson = true;
      clearTimeout(jsonTimer);
      jsonTimer = setTimeout(() => {
        copiedJson = false;
      }, 1600);
    },
    "Failed to copy JSON preview",
  );
}

function copyError() {
  copyTextSafe(
    item?.lastDelivery?.error,
    () => {
      copiedError = true;
      clearTimeout(errTimer);
      errTimer = setTimeout(() => {
        copiedError = false;
      }, 1600);
    },
    "Failed to copy error details",
  );
}
</script>

<Drawer
  bind:open={drawerOpen}
  title={drawerTitle}
  description={item ? `IAM: ${item.iam}` : ""}
  onclose={() => onclose?.()}
>
  {#snippet lead()}
    <span
      class="grid size-8 shrink-0 place-items-center rounded-lg bg-sidebar text-muted-foreground ring-1 ring-border"
    >
      <Icon name="file" size={16} />
    </span>
  {/snippet}

  {#snippet actions()}
    {#if item}
      <Button
        variant="secondary"
        size="xs"
        leadingIcon="persist"
        iconSize={12.5}
        loading={writing}
        disabled={busy}
        onclick={() => onwrite?.(item)}
      >
        Write
      </Button>
      <Button
        variant="secondary"
        size="xs"
        disabled={busy || writing}
        onclick={() => onedit?.(item)}
      >
        <Icon name="edit" size={12.5} />
        Edit
      </Button>
    {/if}
  {/snippet}

  {#if item}
    <div class="flex flex-col gap-4">
      <!-- Target & Status -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center justify-between gap-2 pb-3">
          <Tag tone="outline" class="tabular-nums">
            {item.preview?.ip?.length ?? 0} resolved {(item.preview?.ip?.length ?? 0) === 1 ? "IP" : "IPs"}
          </Tag>

          <div class="flex items-center gap-2 text-xs text-muted-foreground">
            <span>{item.enabled ? "Enabled" : "Paused"}</span>
            <Switch
              checked={item.enabled}
              disabled={busy}
              label="Toggle touch file {item.path}"
              onchange={(next) => ontoggle?.(item, next)}
            />
          </div>
        </div>

        <dl class="flex flex-col gap-3.5 text-sm">
          <div class="flex flex-col gap-1">
            <dt class="text-xs font-medium text-muted-foreground">Destination File Path</dt>
            <dd>
              <CopyText wrap value={item.path} label="Copy file path" />
            </dd>
          </div>

          <div class="flex flex-col gap-1.5">
            <dt class="text-xs font-medium text-muted-foreground">IAM Record or Alias</dt>
            <dd class="flex flex-col gap-2">
              <CopyText wrap value={item.iam} label="Copy IAM name" />
              <div>
                <Button variant="secondary" size="xs" onclick={inspectIamRecord}>
                  <Icon name="globe" size={13} />
                  Record History
                </Button>
              </div>
            </dd>
          </div>
        </dl>
      </section>

      <!-- Live JSON Preview -->
      {#if formattedJson}
        <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
          <div class="flex items-center justify-between gap-2 pb-2.5">
            <h2 class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
              Live JSON Preview
            </h2>
            <Button variant="ghost" size="xs" onclick={copyJson}>
              <Icon name={copiedJson ? "check" : "copy"} size={12.5} class={copiedJson ? "text-success" : ""} />
              {copiedJson ? "Copied" : "Copy JSON"}
            </Button>
          </div>

          <pre class="max-h-64 overflow-auto rounded-lg border border-border bg-sidebar p-3 font-mono text-xs leading-relaxed tabular-nums text-foreground">{formattedJson}</pre>
        </section>
      {/if}

      <!-- Last Write -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center justify-between gap-2 pb-2.5">
          <h2 class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
            Last Write
          </h2>
          {#if item.lastDelivery?.error}
            <Button variant="ghost" size="xs" onclick={copyError}>
              <Icon name={copiedError ? "check" : "copy"} size={12.5} class={copiedError ? "text-success" : ""} />
              {copiedError ? "Copied" : "Copy Error"}
            </Button>
          {/if}
        </div>

        {#if item.lastDelivery}
          <div class="flex flex-col gap-2.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <Tag
                tone={item.lastDelivery.status === "ok" ? "success" : "danger"}
                dot
                class="tabular-nums"
              >
                {deliveryStatusLabel(item.lastDelivery)}
              </Tag>
              <span
                class="font-mono text-xs tabular-nums text-muted-foreground"
                title={formatDateTime(item.lastDelivery.createdAt)}
              >
                {formatRelative(item.lastDelivery.createdAt)} · {formatDateTime(item.lastDelivery.createdAt)}
              </span>
            </div>

            {#if item.lastDelivery.error}
              <div class="rounded-lg bg-[var(--badge-red-bg)] px-3 py-2 font-mono text-xs leading-relaxed break-all text-[var(--badge-red-fg)]">
                {item.lastDelivery.error}
              </div>
            {/if}
          </div>
        {:else}
          <p class="text-xs text-muted-foreground">
            This touch file has not been written yet.
          </p>
        {/if}
      </section>

      <!-- Danger Zone -->
      <section class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-card px-4 py-3 shadow-panel">
        <span class="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">
          Stop mirroring updates to this path
        </span>
        <Button
          variant="danger-ghost"
          size="xs"
          disabled={busy || writing}
          onclick={() => ondelete?.(item)}
        >
          <Icon name="trash" size={13} />
          Delete Rule
        </Button>
      </section>
    </div>
  {/if}
</Drawer>
