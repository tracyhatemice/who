<script>
import { tick } from "svelte";
import Button from "../components/Button.svelte";
import Dialog from "../components/Dialog.svelte";
import Icon from "../components/Icon.svelte";
import Switch from "../components/Switch.svelte";
import Tag from "../components/Tag.svelte";
import { createWebhook, updateWebhook } from "../lib/api.js";
import { bumpDataVersion } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

const SECRET_MASK = "••••••••";
const METHODS = ["POST", "PUT", "PATCH", "GET", "DELETE", "HEAD"];

let {
  open = $bindable(false),
  mode = "create",
  webhook = null,
  existingRecords = [],
  onsaved = undefined,
} = $props();

const uid = $props.id();

let formEl = $state(null);
let iam = $state("");
let method = $state("POST");
let targetUrl = $state("");
let headerRows = $state([]);
let enabled = $state(true);
let saving = $state(false);
let submitError = $state("");

let touched = $state({});
let fieldErrors = $state({});
let nextRowId = 1;

const plainIamNames = $derived(
  existingRecords.filter((r) => !r.isAlias).map((r) => r.iam),
);

$effect(() => {
  if (!open) return;
  submitError = "";
  touched = {};
  fieldErrors = {};
  if (mode === "edit" && webhook) {
    iam = webhook.iam ?? "";
    method = webhook.method || "POST";
    targetUrl = webhook.url ?? "";
    enabled = Boolean(webhook.enabled);
    const entries = Object.entries(webhook.headers ?? {});
    headerRows = entries.map(([k, v]) => ({
      id: nextRowId++,
      originalKey: k,
      name: k,
      value: v || SECRET_MASK,
      revealed: false,
    }));
  } else {
    iam = "";
    method = "POST";
    targetUrl = "";
    enabled = true;
    headerRows = [];
  }
});

function addHeaderRow() {
  headerRows = [
    ...headerRows,
    {
      id: nextRowId++,
      originalKey: null,
      name: "",
      value: "",
      revealed: true,
    },
  ];
}

function removeHeaderRow(rowId) {
  headerRows = headerRows.filter((r) => r.id !== rowId);
  if (fieldErrors.headers) {
    const next = { ...fieldErrors };
    delete next.headers;
    fieldErrors = next;
  }
}

async function startReplaceSecret(row) {
  row.value = "";
  row.revealed = true;
  await tick();
  document.getElementById(`${uid}-hv-${row.id}`)?.focus();
}

function restoreStoredSecret(row) {
  row.name = row.originalKey;
  row.value = SECRET_MASK;
  row.revealed = false;
  if (fieldErrors.headers) {
    const msg = validateField("headers");
    if (!msg) {
      const next = { ...fieldErrors };
      delete next.headers;
      fieldErrors = next;
    } else {
      fieldErrors = { ...fieldErrors, headers: msg };
    }
  }
}

function validateField(name) {
  if (name === "iam") {
    const v = iam.trim();
    if (!v) return "Enter the IAM record name that triggers this webhook.";
    if (/[\s/?#]/.test(v)) return "IAM name cannot contain spaces, slashes, or ?/#.";
    return "";
  }
  if (name === "url") {
    const v = targetUrl.trim();
    if (!v) return "Enter the destination HTTP or HTTPS URL.";
    try {
      const parsed = new URL(v);
      if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
        return "Webhook URL must start with http:// or https://.";
      }
    } catch {
      return "Enter a valid URL starting with http:// or https://.";
    }
    return "";
  }
  if (name === "headers") {
    const seen = new Set();
    for (const row of headerRows) {
      const k = row.name.trim();
      const v = row.value.trim();
      if (!k && !v && !row.originalKey) continue;
      if (!k) {
        return row.originalKey
          ? `Enter a header name, click "Keep stored", or remove the header.`
          : "Every custom header must have a header name.";
      }
      if (/\s/.test(k) || k.includes(":")) {
        return `Header name "${k}" cannot contain spaces or colons.`;
      }
      const lower = k.toLowerCase();
      if (seen.has(lower)) {
        return `Duplicate header name "${k}".`;
      }
      seen.add(lower);
      if (!v) {
        return row.originalKey
          ? `Enter a new value for "${k}", click "Keep stored", or remove the header.`
          : `Enter a value for header "${k}" or remove the row.`;
      }
      if (row.originalKey && k !== row.originalKey && row.value === SECRET_MASK) {
        return `Enter a new value when renaming stored header "${row.originalKey}" to "${k}".`;
      }
      if (!row.originalKey && row.value === SECRET_MASK) {
        return `Enter an actual header value for "${k}".`;
      }
    }
    return "";
  }
  return "";
}

function handleInput(name) {
  touched[name] = true;
  submitError = "";
  if (fieldErrors[name]) {
    const msg = validateField(name);
    if (!msg) {
      const next = { ...fieldErrors };
      delete next[name];
      fieldErrors = next;
    }
  }
}

function handleBlur(name) {
  if (!touched[name]) return;
  const msg = validateField(name);
  if (msg) {
    fieldErrors = { ...fieldErrors, [name]: msg };
  } else if (fieldErrors[name]) {
    const next = { ...fieldErrors };
    delete next[name];
    fieldErrors = next;
  }
}

function describedBy(hintId, errId, hasErr) {
  const parts = [];
  if (hintId) parts.push(hintId);
  if (hasErr && errId) parts.push(errId);
  return parts.length ? parts.join(" ") : undefined;
}

async function handleSubmit(e) {
  e.preventDefault();
  if (saving) return;

  const nextErrors = {};
  for (const n of ["iam", "url", "headers"]) {
    const msg = validateField(n);
    if (msg) nextErrors[n] = msg;
  }

  if (Object.keys(nextErrors).length > 0) {
    touched = { iam: true, url: true, headers: true };
    fieldErrors = nextErrors;
    await tick();
    formEl?.querySelector('[aria-invalid="true"]')?.focus();
    return;
  }

  const headersObj = {};
  for (const row of headerRows) {
    const k = row.name.trim();
    if (!k && !row.value.trim() && !row.originalKey) continue;
    headersObj[k] = row.value;
  }

  saving = true;
  submitError = "";

  const payload = {
    iam: iam.trim(),
    method,
    url: targetUrl.trim(),
    headers: headersObj,
    enabled,
  };

  try {
    const saved =
      mode === "edit" && webhook
        ? await updateWebhook(webhook.id, payload)
        : await createWebhook(payload);

    toast.success(
      mode === "edit" ? "Updated webhook" : "Created webhook",
      `${payload.method} ${payload.url}`,
    );
    bumpDataVersion();
    open = false;
    onsaved?.(saved);
  } catch (err) {
    submitError = err?.message || "Failed to save webhook.";
  } finally {
    saving = false;
  }
}
</script>

<Dialog
  bind:open
  size="md"
  title={mode === "edit" ? "Edit Webhook" : "New HTTP Webhook"}
  description="Send a JSON notification (iam, ip, timestamp) whenever an IAM host's IP changes."
>
  <form
    bind:this={formEl}
    id="{uid}-form"
    novalidate
    class="who-validated-form flex flex-col gap-4"
    onsubmit={handleSubmit}
  >
    <!-- IAM Name -->
    <div class="flex flex-col gap-1">
      <label for="{uid}-iam" class="text-xs font-medium text-foreground">
        IAM Host Record <span aria-hidden="true" class="text-destructive">*</span>
      </label>
      <span id="{uid}-iam-hint" class="text-xs text-muted-foreground">
        Plain IAM record whose IP transitions trigger this webhook.
      </span>
      <input
        id="{uid}-iam"
        name="iam"
        type="text"
        required
        list={plainIamNames.length ? `${uid}-iam-list` : undefined}
        autocorrect="off"
        autocapitalize="none"
        spellcheck="false"
        placeholder="e.g. openwrt-wan"
        bind:value={iam}
        aria-invalid={fieldErrors.iam ? "true" : "false"}
        aria-describedby={describedBy(`${uid}-iam-hint`, `${uid}-iam-err`, Boolean(fieldErrors.iam))}
        oninput={() => handleInput("iam")}
        onblur={() => handleBlur("iam")}
        class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
      />
      {#if plainIamNames.length}
        <datalist id="{uid}-iam-list">
          {#each plainIamNames as candidate (candidate)}
            <option value={candidate}></option>
          {/each}
        </datalist>
      {/if}
      {#if fieldErrors.iam}
        <p id="{uid}-iam-err" class="flex items-center gap-1.5 text-xs text-error">
          <Icon name="alert" size={13} />
          <span>{fieldErrors.iam}</span>
        </p>
      {/if}
    </div>

    <!-- HTTP Method (6 options -> <select> per modern-web-guidance `forms`) & Target URL -->
    <div class="grid grid-cols-1 gap-3 sm:grid-cols-[7.5rem_1fr]">
      <div class="flex flex-col gap-1">
        <label for="{uid}-method" class="text-xs font-medium text-foreground">
          Method
        </label>
        <select
          id="{uid}-method"
          name="method"
          bind:value={method}
          aria-invalid="false"
          class="mt-auto h-9 w-full rounded-lg border border-input bg-background px-2.5 font-mono text-xs font-semibold text-foreground shadow-2xs outline-none focus:border-ring focus:ring-2 focus:ring-ring/40"
        >
          {#each METHODS as m (m)}
            <option value={m}>{m}</option>
          {/each}
        </select>
      </div>

      <div class="flex flex-col gap-1">
        <label for="{uid}-url" class="text-xs font-medium text-foreground">
          Destination URL <span aria-hidden="true" class="text-destructive">*</span>
        </label>
        <input
          id="{uid}-url"
          name="url"
          type="url"
          required
          autocorrect="off"
          autocapitalize="none"
          spellcheck="false"
          placeholder="https://hooks.example.com/who-ddns"
          bind:value={targetUrl}
          aria-invalid={fieldErrors.url ? "true" : "false"}
          aria-describedby={fieldErrors.url ? `${uid}-url-err` : undefined}
          oninput={() => handleInput("url")}
          onblur={() => handleBlur("url")}
          class="mt-auto h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
        />
      </div>
    </div>
    {#if fieldErrors.url}
      <p id="{uid}-url-err" class="-mt-2 flex items-center gap-1.5 text-xs text-error">
        <Icon name="alert" size={13} />
        <span>{fieldErrors.url}</span>
      </p>
    {/if}

    <!-- Custom Headers Key-Value Editor -->
    <fieldset class="flex flex-col gap-2">
      <div class="flex items-center justify-between gap-2">
        <legend class="text-xs font-medium text-foreground">
          Custom HTTP Headers
          <span class="font-normal text-muted-foreground">(masked at rest)</span>
        </legend>
        <Button variant="secondary" size="xs" onclick={addHeaderRow}>
          <Icon name="plus" size={12} />
          Add Header
        </Button>
      </div>

      <p class="text-xs text-muted-foreground">
        Unedited <code class="font-mono">{SECRET_MASK}</code> values keep their stored secret on save.
      </p>

      {#if headerRows.length === 0}
        <div class="rounded-lg border border-dashed border-border px-3 py-2.5 text-xs text-muted-foreground">
          No custom headers configured. <code class="font-mono">Content-Type: application/json</code> is sent by default.
        </div>
      {:else}
        <div class="flex flex-col gap-2">
          {#each headerRows as row, idx (row.id)}
            {@const isPreserved = Boolean(row.originalKey) && row.value === SECRET_MASK}
            <div class="flex flex-col gap-1.5 rounded-lg border border-border bg-sidebar/50 p-2.5 sm:flex-row sm:items-center">
              <div class="min-w-0 flex-1">
                <label for="{uid}-hk-{row.id}" class="sr-only">
                  Header {idx + 1} name
                </label>
                <input
                  id="{uid}-hk-{row.id}"
                  type="text"
                  autocorrect="off"
                  autocapitalize="none"
                  spellcheck="false"
                  placeholder="Authorization"
                  bind:value={row.name}
                  aria-invalid={fieldErrors.headers ? "true" : "false"}
                  oninput={() => handleInput("headers")}
                  onblur={() => handleBlur("headers")}
                  class="h-8 w-full rounded-md border border-input bg-background px-2.5 font-mono text-xs text-foreground outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
                />
              </div>

              <div class="flex min-w-0 flex-[1.35] items-center gap-1.5">
                <label for="{uid}-hv-{row.id}" class="sr-only">
                  Header {idx + 1} value
                </label>
                <input
                  id="{uid}-hv-{row.id}"
                  type={isPreserved || !row.revealed ? "password" : "text"}
                  readonly={isPreserved}
                  autocomplete="off"
                  autocorrect="off"
                  autocapitalize="none"
                  spellcheck="false"
                  placeholder="Bearer secret-token"
                  bind:value={row.value}
                  aria-invalid={fieldErrors.headers && !isPreserved && !row.value.trim() ? "true" : "false"}
                  oninput={() => handleInput("headers")}
                  onblur={() => handleBlur("headers")}
                  class="h-8 min-w-0 flex-1 rounded-md border border-input bg-background px-2.5 font-mono text-xs text-foreground outline-none placeholder:font-sans placeholder:text-faint-foreground read-only:cursor-default read-only:bg-muted/65 read-only:text-muted-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
                />

                {#if isPreserved}
                  <Tag tone="outline">Stored</Tag>
                  <Button
                    variant="ghost"
                    size="xs"
                    onclick={() => startReplaceSecret(row)}
                  >
                    Replace
                  </Button>
                {:else}
                  <button
                    type="button"
                    aria-pressed={row.revealed}
                    aria-label="Show value for header {row.name || idx + 1}"
                    onclick={() => (row.revealed = !row.revealed)}
                    class="rounded px-1.5 py-1 text-[11px] font-medium text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
                  >
                    {row.revealed ? "Hide" : "Show"}
                  </button>
                  {#if row.originalKey}
                    <Button
                      variant="ghost"
                      size="xs"
                      onclick={() => restoreStoredSecret(row)}
                    >
                      Keep stored
                    </Button>
                  {/if}
                {/if}

                <Button
                  variant="danger-ghost"
                  size="xs"
                  icon
                  aria-label="Remove header {row.name || idx + 1}"
                  onclick={() => removeHeaderRow(row.id)}
                >
                  <Icon name="trash" size={13} />
                </Button>
              </div>
            </div>
          {/each}
        </div>
      {/if}

      {#if fieldErrors.headers}
        <p class="flex items-center gap-1.5 text-xs text-error">
          <Icon name="alert" size={13} />
          <span>{fieldErrors.headers}</span>
        </p>
      {/if}
    </fieldset>

    <!-- Enabled Switch -->
    <div class="flex items-center justify-between gap-3 rounded-lg border border-border bg-sidebar/55 px-3.5 py-2.5">
      <div class="min-w-0">
        <label for="{uid}-enabled" class="text-xs font-medium text-foreground">
          Webhook Enabled
        </label>
        <p class="text-xs text-muted-foreground">
          Deliver HTTP notifications automatically when <code class="font-mono">{iam.trim() || "{iam}"}</code> changes IP.
        </p>
      </div>
      <Switch id="{uid}-enabled" bind:checked={enabled} label="Enable webhook" />
    </div>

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
      {mode === "edit" ? "Save Changes" : "Create Webhook"}
    </Button>
  {/snippet}
</Dialog>

<style>
  .who-validated-form :is(:user-invalid, [aria-invalid="true"]) {
    border-color: var(--error);
  }
</style>
