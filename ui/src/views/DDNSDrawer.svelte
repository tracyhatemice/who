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
import { providerLabel } from "../lib/providers.js";
import { openRecordDrawer } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

let {
  rule = null,
  busy = false,
  syncing = false,
  onclose = undefined,
  ontoggle = undefined,
  onsync = undefined,
  onedit = undefined,
  ondelete = undefined,
} = $props();

let drawerOpen = $state(false);
let copiedError = $state(false);
let copyTimer = null;

$effect(() => {
  drawerOpen = Boolean(rule);
  copiedError = false;
  clearTimeout(copyTimer);
});

$effect(() => () => clearTimeout(copyTimer));

const ipVersionBadge = $derived.by(() => {
  const v = rule?.ipVersion;
  if (v === "ipv4") return { label: "IPv4 · A", tone: "success" };
  if (v === "ipv6") return { label: "IPv6 · AAAA", tone: "brand" };
  return { label: "Auto · A/AAAA", tone: "outline" };
});

function inspectIamRecord() {
  if (!rule?.iam) return;
  const targetIam = rule.iam;
  onclose?.();
  openRecordDrawer(targetIam);
}

async function copyError() {
  const value = rule?.lastDelivery?.error;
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
  title={rule?.domain || "DDNS Rule"}
  description={rule ? `${providerLabel(rule.provider)} · ${rule.iam}` : ""}
  onclose={() => onclose?.()}
>
  {#snippet lead()}
    <span
      class="grid size-8 shrink-0 place-items-center rounded-lg bg-sidebar text-muted-foreground ring-1 ring-border"
    >
      <Icon name="share" size={16} />
    </span>
  {/snippet}

  {#snippet actions()}
    {#if rule}
      <Button
        variant="secondary"
        size="xs"
        leadingIcon="bolt"
        iconSize={12.5}
        loading={syncing}
        disabled={busy}
        onclick={() => onsync?.(rule)}
      >
        Sync
      </Button>
      <Button
        variant="secondary"
        size="xs"
        disabled={busy || syncing}
        onclick={() => onedit?.(rule)}
      >
        <Icon name="edit" size={12.5} />
        Edit
      </Button>
    {/if}
  {/snippet}

  {#if rule}
    <div class="flex flex-col gap-4">
      <!-- Status & Enable -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <Tag tone="brand">{providerLabel(rule.provider)}</Tag>
            <Tag tone={ipVersionBadge.tone}>{ipVersionBadge.label}</Tag>
            <Tag tone="outline" class="font-mono tabular-nums">
              TTL {rule.ttl}s
            </Tag>
          </div>

          <div class="flex items-center gap-2 text-xs text-muted-foreground">
            <span>{rule.enabled ? "Enabled" : "Paused"}</span>
            <Switch
              checked={rule.enabled}
              disabled={busy}
              label="Toggle DDNS rule for {rule.domain}"
              onchange={(next) => ontoggle?.(rule, next)}
            />
          </div>
        </div>
      </section>

      <!-- Configuration -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <h2 class="pb-3 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
          Configuration
        </h2>

        <dl class="flex flex-col gap-3.5 text-sm">
          <div class="flex flex-col gap-1">
            <dt class="text-xs font-medium text-muted-foreground">DNS Domain</dt>
            <dd>
              <CopyText wrap value={rule.domain} label="Copy domain" />
            </dd>
          </div>

          <div class="flex flex-col gap-1.5">
            <dt class="text-xs font-medium text-muted-foreground">IAM Host Record</dt>
            <dd class="flex flex-col gap-2">
              <CopyText wrap value={rule.iam} label="Copy IAM name" />
              <div>
                <Button variant="secondary" size="xs" onclick={inspectIamRecord}>
                  <Icon name="globe" size={13} />
                  Record History
                </Button>
              </div>
            </dd>
          </div>

          {#if rule.zoneId}
            <div class="flex flex-col gap-1">
              <dt class="text-xs font-medium text-muted-foreground">Hosted Zone ID</dt>
              <dd>
                <CopyText wrap value={rule.zoneId} label="Copy zone ID" />
              </dd>
            </div>
          {/if}

          <div class="flex flex-col gap-1">
            <dt class="text-xs font-medium text-muted-foreground">Provider Secret</dt>
            <dd class="font-mono text-xs break-all text-foreground">
              {rule.secretName || `#${rule.secretId}`}
            </dd>
          </div>
        </dl>
      </section>

      <!-- Last Delivery -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center justify-between gap-2 pb-2.5">
          <h2 class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
            Last Delivery
          </h2>
          {#if rule.lastDelivery?.error}
            <Button variant="ghost" size="xs" onclick={copyError}>
              <Icon name={copiedError ? "check" : "copy"} size={12.5} class={copiedError ? "text-success" : ""} />
              {copiedError ? "Copied" : "Copy Error"}
            </Button>
          {/if}
        </div>

        {#if rule.lastDelivery}
          <div class="flex flex-col gap-2.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <Tag
                tone={rule.lastDelivery.status === "ok" ? "success" : "danger"}
                dot
                class="tabular-nums"
              >
                {deliveryStatusLabel(rule.lastDelivery)}
              </Tag>
              <span
                class="font-mono text-xs tabular-nums text-muted-foreground"
                title={formatDateTime(rule.lastDelivery.createdAt)}
              >
                {formatRelative(rule.lastDelivery.createdAt)} · {formatDateTime(rule.lastDelivery.createdAt)}
              </span>
            </div>

            {#if rule.lastDelivery.error}
              <div class="rounded-lg bg-[var(--badge-red-bg)] px-3 py-2 font-mono text-xs leading-relaxed break-all text-[var(--badge-red-fg)]">
                {rule.lastDelivery.error}
              </div>
            {/if}
          </div>
        {:else}
          <p class="text-xs text-muted-foreground">
            No DDNS delivery recorded for this rule yet.
          </p>
        {/if}
      </section>

      <!-- Danger Zone -->
      <section class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-card px-4 py-3 shadow-panel">
        <span class="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">
          Remove this automated DDNS rule
        </span>
        <Button
          variant="danger-ghost"
          size="xs"
          disabled={busy || syncing}
          onclick={() => ondelete?.(rule)}
        >
          <Icon name="trash" size={13} />
          Delete Rule
        </Button>
      </section>
    </div>
  {/if}
</Drawer>
