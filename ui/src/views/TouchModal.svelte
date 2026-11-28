<script>
import { tick } from "svelte";
import Button from "../components/Button.svelte";
import Dialog from "../components/Dialog.svelte";
import Icon from "../components/Icon.svelte";
import Switch from "../components/Switch.svelte";
import { createTouch, updateTouch } from "../lib/api.js";
import { bumpDataVersion } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

let {
  open = $bindable(false),
  mode = "create",
  touchItem = null,
  existingRecords = [],
  onsaved = undefined,
} = $props();

const uid = $props.id();

let formEl = $state(null);
let iam = $state("");
let filePath = $state("");
let enabled = $state(true);
let saving = $state(false);
let submitError = $state("");

let touched = $state({});
let fieldErrors = $state({});

const allIamNames = $derived(existingRecords.map((r) => r.iam));

$effect(() => {
  if (!open) return;
  submitError = "";
  touched = {};
  fieldErrors = {};
  if (mode === "edit" && touchItem) {
    iam = touchItem.iam ?? "";
    filePath = touchItem.path ?? "";
    enabled = Boolean(touchItem.enabled);
  } else {
    iam = "";
    filePath = "";
    enabled = true;
  }
});

function validateField(name) {
  if (name === "iam") {
    const v = iam.trim();
    if (!v) return "Enter the IAM record or alias name to mirror.";
    if (/[\s/?#]/.test(v)) return "IAM name cannot contain spaces, slashes, or ?/#.";
    return "";
  }
  if (name === "path") {
    const v = filePath.trim();
    if (!v) return "Enter the destination JSON file path on the server.";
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
  for (const n of ["iam", "path"]) {
    const msg = validateField(n);
    if (msg) nextErrors[n] = msg;
  }

  if (Object.keys(nextErrors).length > 0) {
    touched = { iam: true, path: true };
    fieldErrors = nextErrors;
    await tick();
    formEl?.querySelector('[aria-invalid="true"]')?.focus();
    return;
  }

  saving = true;
  submitError = "";

  const payload = {
    iam: iam.trim(),
    path: filePath.trim(),
    enabled,
  };

  try {
    const saved =
      mode === "edit" && touchItem
        ? await updateTouch(touchItem.id, payload)
        : await createTouch(payload);

    toast.success(
      mode === "edit" ? "Updated touch file" : "Created touch file",
      payload.path,
    );
    bumpDataVersion();
    open = false;
    onsaved?.(saved);
  } catch (err) {
    submitError = err?.message || "Failed to save touch file.";
  } finally {
    saving = false;
  }
}
</script>

<Dialog
  bind:open
  size="md"
  title={mode === "edit" ? "Edit Touch File" : "New Touch File"}
  description="Write a flattened JSON record (iam, ip array, last_update) to local storage on startup and IP changes."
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
        IAM Record or Alias <span aria-hidden="true" class="text-destructive">*</span>
      </label>
      <span id="{uid}-iam-hint" class="text-xs text-muted-foreground">
        Plain records output <code class="font-mono">[ip]</code>; aliases output resolved member IPs in alias-list order.
      </span>
      <input
        id="{uid}-iam"
        name="iam"
        type="text"
        required
        list={allIamNames.length ? `${uid}-iam-list` : undefined}
        autocorrect="off"
        autocapitalize="none"
        spellcheck="false"
        placeholder="e.g. home-routers or openwrt-wan"
        bind:value={iam}
        aria-invalid={fieldErrors.iam ? "true" : "false"}
        aria-describedby={describedBy(`${uid}-iam-hint`, `${uid}-iam-err`, Boolean(fieldErrors.iam))}
        oninput={() => handleInput("iam")}
        onblur={() => handleBlur("iam")}
        class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
      />
      {#if allIamNames.length}
        <datalist id="{uid}-iam-list">
          {#each allIamNames as candidate (candidate)}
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

    <!-- Path -->
    <div class="flex flex-col gap-1">
      <label for="{uid}-path" class="text-xs font-medium text-foreground">
        Destination File Path <span aria-hidden="true" class="text-destructive">*</span>
      </label>
      <span id="{uid}-path-hint" class="text-xs text-muted-foreground">
        Server filesystem path written with mode <code class="font-mono">0644</code> (must be writable by the <code class="font-mono">who</code> process).
      </span>
      <input
        id="{uid}-path"
        name="path"
        type="text"
        required
        autocorrect="off"
        autocapitalize="none"
        spellcheck="false"
        placeholder="/data/touch/home-routers.json"
        bind:value={filePath}
        aria-invalid={fieldErrors.path ? "true" : "false"}
        aria-describedby={describedBy(`${uid}-path-hint`, `${uid}-path-err`, Boolean(fieldErrors.path))}
        oninput={() => handleInput("path")}
        onblur={() => handleBlur("path")}
        class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
      />
      {#if fieldErrors.path}
        <p id="{uid}-path-err" class="flex items-center gap-1.5 text-xs text-error">
          <Icon name="alert" size={13} />
          <span>{fieldErrors.path}</span>
        </p>
      {/if}
    </div>

    <!-- Enabled Switch -->
    <div class="flex items-center justify-between gap-3 rounded-lg border border-border bg-sidebar/55 px-3.5 py-2.5">
      <div class="min-w-0">
        <label for="{uid}-enabled" class="text-xs font-medium text-foreground">
          Touch File Enabled
        </label>
        <p class="text-xs text-muted-foreground">
          When enabled, saving writes the file immediately and keeps it updated on every IP change.
        </p>
      </div>
      <Switch id="{uid}-enabled" bind:checked={enabled} label="Enable touch file" />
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
      {mode === "edit" ? "Save Changes" : "Create Touch File"}
    </Button>
  {/snippet}
</Dialog>

<style>
  .who-validated-form :is(:user-invalid, [aria-invalid="true"]) {
    border-color: var(--error);
  }
</style>
