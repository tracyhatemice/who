<script>
import { tick } from "svelte";
import Button from "../components/Button.svelte";
import Dialog from "../components/Dialog.svelte";
import Icon from "../components/Icon.svelte";
import Tag from "../components/Tag.svelte";
import { createSecret, updateSecret } from "../lib/api.js";
import {
  DEFAULT_PROVIDER_ID,
  getProviderSpec,
  PROVIDERS,
  providerLabel,
  SECRET_MASK,
} from "../lib/providers.js";
import { bumpDataVersion } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

let {
  open = $bindable(false),
  mode = "create",
  secret = null,
  initialProvider = DEFAULT_PROVIDER_ID,
  onsaved = undefined,
} = $props();

const uid = $props.id();

let formEl = $state(null);
let name = $state("");
let provider = $state(DEFAULT_PROVIDER_ID);
let values = $state({});
let revealed = $state({});
let saving = $state(false);
let submitError = $state("");
let touched = $state({});
let fieldErrors = $state({});

const spec = $derived(getProviderSpec(provider) ?? PROVIDERS[0]);

function hasStoredSecretField(key) {
  return mode === "edit" && Boolean(secret?.credentials?.[key]);
}

function initCredentialValues(targetProvider, existingCreds = {}) {
  const pSpec = getProviderSpec(targetProvider) ?? PROVIDERS[0];
  const next = {};
  for (const f of pSpec.credentialFields) {
    next[f.key] = f.secret ? "" : (existingCreds[f.key] ?? "");
  }
  return next;
}

$effect(() => {
  if (!open) return;
  submitError = "";
  revealed = {};
  touched = {};
  fieldErrors = {};
  if (mode === "edit" && secret) {
    name = secret.name ?? "";
    provider = secret.provider || DEFAULT_PROVIDER_ID;
    values = initCredentialValues(provider, secret.credentials ?? {});
  } else {
    const startProv = getProviderSpec(initialProvider)?.id ?? PROVIDERS[0].id;
    name = "";
    provider = startProv;
    values = initCredentialValues(startProv);
  }
});

function handleProviderChange(e) {
  const nextProv = e.currentTarget.value;
  provider = nextProv;
  values = initCredentialValues(nextProv);
  revealed = {};
  fieldErrors = {};
}

function validateField(fieldName) {
  if (fieldName === "name") {
    const v = String(name ?? "").trim();
    if (!v) return "Enter a unique name for this secret (e.g. aws-main).";
    if (v.length > 128) return "Secret name must be 128 characters or fewer.";
    return "";
  }
  const field = spec?.credentialFields.find((f) => f.key === fieldName);
  if (!field) return "";

  const raw = String(values[field.key] ?? "");
  const trimmed = raw.trim();
  if (field.secret) {
    if (!trimmed && hasStoredSecretField(field.key)) {
      return "";
    }
    if (field.required && !trimmed) {
      return `Enter ${field.label}.`;
    }
    if (raw === SECRET_MASK) {
      return `Enter the actual ${field.label} value.`;
    }
    return "";
  }
  if (field.required && !trimmed) {
    return `Enter ${field.label}.`;
  }
  if (trimmed === SECRET_MASK) {
    return `Enter a valid ${field.label}.`;
  }
  return "";
}

function handleInput(fieldName) {
  touched[fieldName] = true;
  submitError = "";
  if (fieldErrors[fieldName]) {
    const msg = validateField(fieldName);
    if (!msg) {
      const next = { ...fieldErrors };
      delete next[fieldName];
      fieldErrors = next;
    }
  }
}

function handleBlur(fieldName) {
  if (!touched[fieldName]) return;
  const msg = validateField(fieldName);
  if (msg) {
    fieldErrors = { ...fieldErrors, [fieldName]: msg };
  } else if (fieldErrors[fieldName]) {
    const next = { ...fieldErrors };
    delete next[fieldName];
    fieldErrors = next;
  }
}

function describedBy(hintId, errId, hasErr) {
  const parts = [];
  if (hintId) parts.push(hintId);
  if (hasErr && errId) parts.push(errId);
  return parts.length ? parts.join(" ") : undefined;
}

function toggleReveal(key) {
  revealed = { ...revealed, [key]: !revealed[key] };
}

async function handleSubmit(e) {
  e.preventDefault();
  if (saving) return;

  const keys = ["name", ...(spec?.credentialFields.map((f) => f.key) ?? [])];
  const nextErrors = {};
  const nextTouched = {};
  for (const k of keys) {
    nextTouched[k] = true;
    const msg = validateField(k);
    if (msg) nextErrors[k] = msg;
  }

  if (Object.keys(nextErrors).length > 0) {
    touched = nextTouched;
    fieldErrors = nextErrors;
    await tick();
    formEl?.querySelector('[aria-invalid="true"]')?.focus();
    return;
  }

  saving = true;
  submitError = "";

  const credentials = {};
  for (const f of spec?.credentialFields ?? []) {
    const raw = String(values[f.key] ?? "");
    if (f.secret) {
      credentials[f.key] =
        raw !== "" ? raw : hasStoredSecretField(f.key) ? SECRET_MASK : "";
    } else {
      credentials[f.key] = raw.trim();
    }
  }

  const payload = {
    name: name.trim(),
    provider,
    credentials,
  };

  try {
    const saved =
      mode === "edit" && secret
        ? await updateSecret(secret.id, payload)
        : await createSecret(payload);

    toast.success(
      mode === "edit"
        ? `Updated secret ${saved.name}`
        : `Created secret ${saved.name}`,
      providerLabel(saved.provider),
    );
    bumpDataVersion();
    open = false;
    onsaved?.(saved);
  } catch (err) {
    submitError = err?.message || "Failed to save provider secret.";
  } finally {
    saving = false;
  }
}
</script>

<Dialog
  bind:open
  size="sm"
  title={mode === "edit" ? "Edit Provider Secret" : "New Provider Secret"}
  description={mode === "edit"
    ? "Rename or rotate credentials shared by linked DDNS rules."
    : "Save reusable DNS provider credentials to share across DDNS rules."}
>
  <form
    bind:this={formEl}
    id="{uid}-form"
    novalidate
    class="who-validated-form flex flex-col gap-4"
    onsubmit={handleSubmit}
  >
    <!-- Secret Name -->
    <div class="flex flex-col gap-1">
      <label for="{uid}-name" class="text-xs font-medium text-foreground">
        Secret Name <span aria-hidden="true" class="text-destructive">*</span>
      </label>
      <span id="{uid}-name-hint" class="text-xs text-muted-foreground">
        Short identifier referenced by DDNS rules and backups.
      </span>
      <input
        id="{uid}-name"
        name="secretName"
        type="text"
        required
        maxlength="128"
        autocomplete="off"
        autocorrect="off"
        autocapitalize="none"
        spellcheck="false"
        placeholder="e.g. aws-main"
        bind:value={name}
        aria-invalid={fieldErrors.name ? "true" : "false"}
        aria-describedby={describedBy(`${uid}-name-hint`, `${uid}-name-err`, Boolean(fieldErrors.name))}
        oninput={() => handleInput("name")}
        onblur={() => handleBlur("name")}
        class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
      />
      {#if fieldErrors.name}
        <p id="{uid}-name-err" class="flex items-center gap-1.5 text-xs text-error">
          <Icon name="alert" size={13} />
          <span>{fieldErrors.name}</span>
        </p>
      {/if}
    </div>

    <!-- DNS Provider -->
    <div class="flex flex-col gap-1">
      <label for="{uid}-provider" class="text-xs font-medium text-foreground">
        DNS Provider <span aria-hidden="true" class="text-destructive">*</span>
      </label>
      {#if mode === "edit"}
        <div class="flex items-center justify-between gap-2 rounded-lg border border-border bg-sidebar/60 px-3 py-2">
          <Tag tone="brand">{providerLabel(provider)}</Tag>
          <span class="text-xs text-muted-foreground">Provider is fixed after creation.</span>
        </div>
      {:else}
        <select
          id="{uid}-provider"
          name="provider"
          value={provider}
          onchange={handleProviderChange}
          aria-invalid="false"
          class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 text-sm text-foreground shadow-2xs outline-none focus:border-ring focus:ring-2 focus:ring-ring/40"
        >
          {#each PROVIDERS as p (p.id)}
            <option value={p.id}>{p.label}</option>
          {/each}
        </select>
      {/if}
    </div>

    <!-- Dynamic Credential Fields -->
    {#each spec?.credentialFields ?? [] as field (field.key)}
      {@const hasStored = hasStoredSecretField(field.key)}
      {@const isShown = Boolean(revealed[field.key])}
      {@const errMsg = fieldErrors[field.key]}
      <div class="flex flex-col gap-1">
        <div class="flex items-center justify-between gap-2">
          <label for="{uid}-cred-{field.key}" class="text-xs font-medium text-foreground">
            {field.label}
            {#if field.required && !hasStored}
              <span aria-hidden="true" class="text-destructive">*</span>
            {/if}
          </label>
          {#if field.secret && values[field.key]}
            <button
              type="button"
              aria-pressed={isShown}
              aria-label="{isShown ? 'Hide' : 'Show'} {field.label}"
              onclick={() => toggleReveal(field.key)}
              class="text-xs font-medium text-muted-foreground hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
            >
              {isShown ? "Hide" : "Show"}
            </button>
          {/if}
        </div>

        <span id="{uid}-cred-{field.key}-hint" class="text-xs text-muted-foreground">
          {#if field.secret && hasStored}
            Stored secret preserved when left blank.
          {:else}
            {field.hint}
          {/if}
        </span>

        <input
          id="{uid}-cred-{field.key}"
          name={field.key}
          type={field.secret && !isShown ? "password" : "text"}
          required={field.required && !hasStored}
          autocomplete={field.secret ? "new-password" : "off"}
          autocorrect="off"
          autocapitalize="none"
          spellcheck="false"
          placeholder={field.secret && hasStored
            ? `${SECRET_MASK} (unchanged — enter new value to replace)`
            : field.placeholder}
          bind:value={values[field.key]}
          aria-invalid={errMsg ? "true" : "false"}
          aria-describedby={describedBy(`${uid}-cred-${field.key}-hint`, `${uid}-cred-${field.key}-err`, Boolean(errMsg))}
          oninput={() => handleInput(field.key)}
          onblur={() => handleBlur(field.key)}
          class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
        />

        {#if errMsg}
          <p id="{uid}-cred-{field.key}-err" class="flex items-center gap-1.5 text-xs text-error">
            <Icon name="alert" size={13} />
            <span>{errMsg}</span>
          </p>
        {/if}
      </div>
    {/each}

    {#if submitError}
      <div
        role="alert"
        class="flex items-start gap-2 rounded-lg border border-destructive/30 bg-[var(--badge-red-bg)] px-3 py-2 text-xs text-[var(--badge-red-fg)]"
      >
        <Icon name="alert" size={14} class="mt-0.5 shrink-0" />
        <span>{submitError}</span>
      </div>
    {/if}
  </form>

  {#snippet footer()}
    <Button onclick={() => (open = false)}>Cancel</Button>
    <Button
      type="submit"
      form="{uid}-form"
      variant="primary"
      loading={saving}
    >
      {mode === "edit" ? "Save Secret" : "Create Secret"}
    </Button>
  {/snippet}
</Dialog>

<style>
  .who-validated-form :is(:user-invalid, [aria-invalid="true"]) {
    border-color: var(--error);
  }
</style>
