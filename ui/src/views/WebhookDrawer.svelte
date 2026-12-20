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
  webhook = null,
  busy = false,
  testing = false,
  onclose = undefined,
  ontoggle = undefined,
  ontest = undefined,
  onedit = undefined,
  ondelete = undefined,
} = $props();

let drawerOpen = $state(false);
let copiedError = $state(false);
let copyTimer = null;

$effect(() => {
  drawerOpen = Boolean(webhook);
  copiedError = false;
  clearTimeout(copyTimer);
});

$effect(() => () => clearTimeout(copyTimer));

const headerEntries = $derived(Object.entries(webhook?.headers ?? {}));

function inspectIamRecord() {
  if (!webhook?.iam) return;
  const targetIam = webhook.iam;
  onclose?.();
  openRecordDrawer(targetIam);
}

async function copyError() {
  const value = webhook?.lastDelivery?.error;
  if (!value) return;
  try {
    const ok = await copyToClipboard(value);
    if (!ok) return;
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
  title={webhook ? `${webhook.method} Webhook` : "Webhook"}
  description={webhook ? `IAM: ${webhook.iam}` : ""}
  onclose={() => onclose?.()}
>
  {#snippet lead()}
    <span
      class="grid size-8 shrink-0 place-items-center rounded-lg bg-sidebar text-muted-foreground ring-1 ring-border"
    >
      <Icon name="webhook" size={16} />
    </span>
  {/snippet}

  {#snippet actions()}
    {#if webhook}
      <Button
        variant="secondary"
        size="xs"
        leadingIcon="bolt"
        iconSize={12.5}
        loading={testing}
        disabled={busy}
        onclick={() => ontest?.(webhook)}
      >
        Test
      </Button>
      <Button
        variant="secondary"
        size="xs"
        disabled={busy || testing}
        onclick={() => onedit?.(webhook)}
      >
        <Icon name="edit" size={12.5} />
        Edit
      </Button>
    {/if}
  {/snippet}

  {#if webhook}
    <div class="flex flex-col gap-4">
      <!-- Endpoint & Status -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center justify-between gap-2 pb-3">
          <Tag tone="brand" class="font-mono">{webhook.method}</Tag>

          <div class="flex items-center gap-2 text-xs text-muted-foreground">
            <span>{webhook.enabled ? "Enabled" : "Paused"}</span>
            <Switch
              checked={webhook.enabled}
              disabled={busy}
              label="Toggle webhook to {webhook.url}"
              onchange={(next) => ontoggle?.(webhook, next)}
            />
          </div>
        </div>

        <dl class="flex flex-col gap-3.5 text-sm">
          <div class="flex flex-col gap-1">
            <dt class="text-xs font-medium text-muted-foreground">Destination URL</dt>
            <dd>
              <CopyText wrap value={webhook.url} label="Copy webhook URL" />
            </dd>
          </div>

          <div class="flex flex-col gap-1.5">
            <dt class="text-xs font-medium text-muted-foreground">IAM Record</dt>
            <dd class="flex flex-col gap-2">
              <CopyText wrap value={webhook.iam} label="Copy IAM name" />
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

      <!-- Custom Headers -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <h2 class="pb-2.5 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
          Custom Headers ({headerEntries.length})
        </h2>

        {#if headerEntries.length > 0}
          <ul class="divide-y divide-border rounded-lg border border-border bg-sidebar/55">
            {#each headerEntries as [key, val] (key)}
              <li class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 px-3 py-2 font-mono text-xs">
                <span class="min-w-0 break-all font-medium text-foreground">{key}</span>
                <span class="min-w-0 break-all text-muted-foreground">{val}</span>
              </li>
            {/each}
          </ul>
        {:else}
          <p class="text-xs text-muted-foreground">No custom HTTP headers configured.</p>
        {/if}
      </section>

      <!-- Last Delivery -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center justify-between gap-2 pb-2.5">
          <h2 class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
            Last Delivery
          </h2>
          {#if webhook.lastDelivery?.error}
            <Button variant="ghost" size="xs" onclick={copyError}>
              <Icon name={copiedError ? "check" : "copy"} size={12.5} class={copiedError ? "text-success" : ""} />
              {copiedError ? "Copied" : "Copy Error"}
            </Button>
          {/if}
        </div>

        {#if webhook.lastDelivery}
          <div class="flex flex-col gap-2.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <Tag
                tone={webhook.lastDelivery.status === "ok" ? "success" : "danger"}
                dot
                class="tabular-nums"
              >
                {deliveryStatusLabel(webhook.lastDelivery)}
              </Tag>
              <span
                class="font-mono text-xs tabular-nums text-muted-foreground"
                title={formatDateTime(webhook.lastDelivery.createdAt)}
              >
                {formatRelative(webhook.lastDelivery.createdAt)} · {formatDateTime(webhook.lastDelivery.createdAt)}
              </span>
            </div>

            {#if webhook.lastDelivery.error}
              <div class="rounded-lg bg-[var(--badge-red-bg)] px-3 py-2 font-mono text-xs leading-relaxed break-all text-[var(--badge-red-fg)]">
                {webhook.lastDelivery.error}
              </div>
            {/if}
          </div>
        {:else}
          <p class="text-xs text-muted-foreground">
            No delivery recorded for this webhook yet.
          </p>
        {/if}
      </section>

      <!-- Danger Zone -->
      <section class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-card px-4 py-3 shadow-panel">
        <span class="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">
          Remove this webhook notification rule
        </span>
        <Button
          variant="danger-ghost"
          size="xs"
          disabled={busy || testing}
          onclick={() => ondelete?.(webhook)}
        >
          <Icon name="trash" size={13} />
          Delete Webhook
        </Button>
      </section>
    </div>
  {/if}
</Drawer>
