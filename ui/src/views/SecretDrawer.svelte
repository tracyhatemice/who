<script>
import Button from "../components/Button.svelte";
import CopyText from "../components/CopyText.svelte";
import Drawer from "../components/Drawer.svelte";
import Icon from "../components/Icon.svelte";
import Tag from "../components/Tag.svelte";
import {
  formatDateTime,
  formatNumber,
  formatRelative,
} from "../lib/format.js";
import {
  getProviderSpec,
  hasMissingRequiredSecret,
  providerLabel,
  SECRET_MASK,
} from "../lib/providers.js";

let {
  secret = null,
  deleting = false,
  onclose = undefined,
  onedit = undefined,
  ondelete = undefined,
} = $props();

let drawerOpen = $state(false);

$effect(() => {
  drawerOpen = Boolean(secret);
});

const usageCount = $derived(secret?.usageCount ?? 0);
const inUse = $derived(usageCount > 0);
const missingSecret = $derived(hasMissingRequiredSecret(secret));
const spec = $derived(secret ? getProviderSpec(secret.provider) : null);

const credentialRows = $derived.by(() => {
  if (!secret) return [];
  const creds = secret.credentials ?? {};
  const rows = [];
  const seen = new Set();

  if (spec) {
    for (const f of spec.credentialFields) {
      seen.add(f.key);
      rows.push({
        key: f.key,
        label: f.label,
        secret: Boolean(f.secret),
        required: Boolean(f.required),
        value: creds[f.key] ?? "",
      });
    }
  }

  for (const [k, v] of Object.entries(creds)) {
    if (seen.has(k)) continue;
    const isSecret = v === SECRET_MASK || /secret|token|password/i.test(k);
    rows.push({
      key: k,
      label: k,
      secret: isSecret,
      required: false,
      value: v ?? "",
    });
  }

  return rows;
});
</script>

<Drawer
  bind:open={drawerOpen}
  title={secret?.name || "Provider Secret"}
  description={secret
    ? `${providerLabel(secret.provider)} · ${inUse ? `${formatNumber(usageCount)} ${usageCount === 1 ? "rule" : "rules"}` : "Unused"}`
    : ""}
  onclose={() => onclose?.()}
>
  {#snippet lead()}
    <span
      class="grid size-8 shrink-0 place-items-center rounded-lg bg-sidebar text-muted-foreground ring-1 ring-border"
    >
      <Icon name="key" size={16} />
    </span>
  {/snippet}

  {#snippet actions()}
    {#if secret}
      <Button
        variant="secondary"
        size="xs"
        disabled={deleting}
        onclick={() => onedit?.(secret)}
      >
        <Icon name="edit" size={12.5} />
        Edit
      </Button>
    {/if}
  {/snippet}

  {#if secret}
    <div class="flex flex-col gap-4">
      <!-- Identity & Usage -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="flex flex-wrap items-center gap-1.5 pb-3">
          <Tag tone="brand">{providerLabel(secret.provider)}</Tag>
          {#if inUse}
            <Tag tone="outline" class="tabular-nums">
              {formatNumber(usageCount)} {usageCount === 1 ? "rule" : "rules"}
            </Tag>
          {:else}
            <Tag tone="neutral">Unused</Tag>
          {/if}
          {#if missingSecret}
            <Tag tone="warning" dot>Needs secret</Tag>
          {/if}
        </div>

        {#if missingSecret}
          <div class="mb-3 rounded-lg bg-[var(--badge-amber-bg)] px-3 py-2 text-xs leading-relaxed text-[var(--badge-amber-fg)]">
            A required secret credential is missing (for example after a structural backup import). Click Edit to provide it before syncing DDNS rules.
          </div>
        {/if}

        <dl class="flex flex-col gap-3 text-sm">
          <div class="flex flex-col gap-1">
            <dt class="text-xs font-medium text-muted-foreground">Secret Name</dt>
            <dd>
              <CopyText wrap value={secret.name} label="Copy secret name" />
            </dd>
          </div>
        </dl>
      </section>

      <!-- Credentials -->
      <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <h2 class="pb-3 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
          Credentials
        </h2>

        {#if credentialRows.length === 0}
          <p class="text-xs text-muted-foreground">No credential fields recorded.</p>
        {:else}
          <dl class="flex flex-col gap-3.5 text-sm">
            {#each credentialRows as field (field.key)}
              <div class="flex flex-col gap-1">
                <dt class="text-xs font-medium text-muted-foreground">{field.label}</dt>
                <dd>
                  {#if field.secret}
                    {#if field.value}
                      <Tag tone="success" dot>Configured ({SECRET_MASK})</Tag>
                    {:else}
                      <Tag tone="warning" dot>Missing</Tag>
                    {/if}
                  {:else if field.value}
                    <CopyText wrap value={field.value} label="Copy {field.label}" />
                  {:else}
                    <span class="text-xs text-faint-foreground">Not set</span>
                  {/if}
                </dd>
              </div>
            {/each}
          </dl>
        {/if}
      </section>

      <!-- Metadata -->
      {#if (secret.createdAt ?? 0) > 0 || (secret.updatedAt ?? 0) > 0}
        <section class="rounded-xl border border-border bg-card p-4 shadow-panel">
          <h2 class="pb-3 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
            Timestamps
          </h2>
          <dl class="flex flex-col gap-2.5 text-xs">
            {#if (secret.createdAt ?? 0) > 0}
              <div class="flex items-center justify-between gap-3">
                <dt class="text-muted-foreground">Created</dt>
                <dd class="font-mono tabular-nums text-foreground">
                  {formatDateTime(secret.createdAt)} ({formatRelative(secret.createdAt)})
                </dd>
              </div>
            {/if}
            {#if (secret.updatedAt ?? 0) > 0}
              <div class="flex items-center justify-between gap-3">
                <dt class="text-muted-foreground">Updated</dt>
                <dd class="font-mono tabular-nums text-foreground">
                  {formatDateTime(secret.updatedAt)} ({formatRelative(secret.updatedAt)})
                </dd>
              </div>
            {/if}
          </dl>
        </section>
      {/if}

      <!-- Deletion / ON DELETE RESTRICT -->
      <section class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-card px-4 py-3 shadow-panel">
        <span class="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">
          {#if inUse}
            Used by {formatNumber(usageCount)} DDNS {usageCount === 1 ? "rule" : "rules"} — reassign or delete those rules before deleting this secret.
          {:else}
            Permanently remove this saved provider secret.
          {/if}
        </span>
        <Button
          variant="danger-ghost"
          size="xs"
          leadingIcon="trash"
          iconSize={13}
          loading={deleting}
          disabled={inUse || deleting}
          onclick={() => ondelete?.(secret)}
        >
          Delete Secret
        </Button>
      </section>
    </div>
  {/if}
</Drawer>
