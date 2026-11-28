<script>
import { tick } from "svelte";
import Button from "../components/Button.svelte";
import Dialog from "../components/Dialog.svelte";
import Icon from "../components/Icon.svelte";
import Switch from "../components/Switch.svelte";
import { createDDNS, updateDDNS } from "../lib/api.js";
import { bumpDataVersion } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

const SECRET_MASK = "••••••••";

let {
  open = $bindable(false),
  mode = "create",
  rule = null,
  existingRecords = [],
  onsaved = undefined,
} = $props();

const uid = $props.id();

let formEl = $state(null);
let iam = $state("");
let domain = $state("");
let zoneId = $state("");
let ipVersion = $state("");
let ttl = $state("300");
let accessKey = $state("");
let secretKey = $state("");
let showSecret = $state(false);
let enabled = $state(true);
let saving = $state(false);
let submitError = $state("");

let touched = $state({});
let fieldErrors = $state({});

const hasStoredSecret = $derived(
  mode === "edit" && Boolean(rule?.secretKey),
);

const plainIamNames = $derived(
  existingRecords.filter((r) => !r.isAlias).map((r) => r.iam),
);

$effect(() => {
  if (!open) return;
  submitError = "";
  showSecret = false;
  touched = {};
  fieldErrors = {};
  if (mode === "edit" && rule) {
    iam = rule.iam ?? "";
    domain = rule.domain ?? "";
    zoneId = rule.zoneId ?? "";
    ipVersion = rule.ipVersion ?? "";
    ttl = String(rule.ttl ?? 300);
    accessKey = rule.accessKey ?? "";
    secretKey = "";
    enabled = Boolean(rule.enabled);
  } else {
    iam = "";
    domain = "";
    zoneId = "";
    ipVersion = "";
    ttl = "300";
    accessKey = "";
    secretKey = "";
    enabled = true;
  }
});

function validateField(name) {
  if (name === "iam") {
    const v = iam.trim();
    if (!v) return "Enter the IAM record name that triggers this rule.";
    if (/[\s/?#]/.test(v)) return "IAM name cannot contain spaces, slashes, or ?/#.";
    return "";
  }
  if (name === "domain") {
    const v = domain.trim();
    if (!v) return "Enter the DNS record domain (e.g. wan.example.com).";
    if (/\s/.test(v) || !v.includes(".")) {
      return "Enter a valid fully-qualified domain name (e.g. wan.example.com).";
    }
    return "";
  }
  if (name === "zoneId") {
    const v = zoneId.trim();
    if (!v) return "Enter your AWS Route53 Hosted Zone ID.";
    if (/\s/.test(v)) return "Zone ID cannot contain whitespace.";
    return "";
  }
  if (name === "ttl") {
    const raw = String(ttl).trim();
    if (raw === "") return "";
    const n = Number(raw);
    if (!Number.isInteger(n) || n < 0) {
      return "TTL must be a whole number of seconds (0 uses default 300s).";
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

  const names = ["iam", "domain", "zoneId", "ttl"];
  const nextErrors = {};
  for (const n of names) {
    const msg = validateField(n);
    if (msg) nextErrors[n] = msg;
  }

  if (Object.keys(nextErrors).length > 0) {
    touched = { iam: true, domain: true, zoneId: true, ttl: true };
    fieldErrors = nextErrors;
    await tick();
    formEl?.querySelector('[aria-invalid="true"]')?.focus();
    return;
  }

  saving = true;
  submitError = "";

  const parsedTtl = String(ttl).trim() === "" ? 300 : Number(String(ttl).trim());
  const nextSecret =
    secretKey !== ""
      ? secretKey
      : hasStoredSecret
        ? SECRET_MASK
        : "";

  const payload = {
    iam: iam.trim(),
    provider: "route53",
    domain: domain.trim(),
    ipVersion,
    zoneId: zoneId.trim(),
    accessKey: accessKey.trim(),
    secretKey: nextSecret,
    ttl: parsedTtl > 0 ? parsedTtl : 300,
    enabled,
  };

  try {
    const saved =
      mode === "edit" && rule
        ? await updateDDNS(rule.id, payload)
        : await createDDNS(payload);

    toast.success(
      mode === "edit"
        ? `Updated Route53 rule ${payload.domain}`
        : `Created Route53 rule ${payload.domain}`,
    );
    bumpDataVersion();
    open = false;
    onsaved?.(saved);
  } catch (err) {
    submitError = err?.message || "Failed to save Route53 DDNS rule.";
  } finally {
    saving = false;
  }
}
</script>

<Dialog
  bind:open
  size="md"
  title={mode === "edit" ? `Edit Route53 Rule` : "New Route53 DDNS Rule"}
  description={mode === "edit"
    ? "Update target record, hosted zone, or TTL without overwriting your stored AWS secret."
    : "Automatically upsert an A or AAAA record in AWS Route53 whenever an IAM host's IP changes."}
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
        Plain IAM record whose IP changes trigger this Route53 update.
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

    <!-- Domain & Zone ID -->
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
      <div class="flex flex-col gap-1">
        <label for="{uid}-domain" class="text-xs font-medium text-foreground">
          DNS Domain <span aria-hidden="true" class="text-destructive">*</span>
        </label>
        <span id="{uid}-domain-hint" class="text-xs text-muted-foreground">
          Record FQDN to upsert.
        </span>
        <input
          id="{uid}-domain"
          name="domain"
          type="text"
          required
          autocorrect="off"
          autocapitalize="none"
          spellcheck="false"
          placeholder="wan.example.com"
          bind:value={domain}
          aria-invalid={fieldErrors.domain ? "true" : "false"}
          aria-describedby={describedBy(`${uid}-domain-hint`, `${uid}-domain-err`, Boolean(fieldErrors.domain))}
          oninput={() => handleInput("domain")}
          onblur={() => handleBlur("domain")}
          class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
        />
        {#if fieldErrors.domain}
          <p id="{uid}-domain-err" class="flex items-center gap-1.5 text-xs text-error">
            <Icon name="alert" size={13} />
            <span>{fieldErrors.domain}</span>
          </p>
        {/if}
      </div>

      <div class="flex flex-col gap-1">
        <label for="{uid}-zone" class="text-xs font-medium text-foreground">
          Route53 Zone ID <span aria-hidden="true" class="text-destructive">*</span>
        </label>
        <span id="{uid}-zone-hint" class="text-xs text-muted-foreground">
          Hosted zone identifier.
        </span>
        <input
          id="{uid}-zone"
          name="zoneId"
          type="text"
          required
          autocorrect="off"
          autocapitalize="none"
          spellcheck="false"
          placeholder="Z0123456789ABCDEF"
          bind:value={zoneId}
          aria-invalid={fieldErrors.zoneId ? "true" : "false"}
          aria-describedby={describedBy(`${uid}-zone-hint`, `${uid}-zone-err`, Boolean(fieldErrors.zoneId))}
          oninput={() => handleInput("zoneId")}
          onblur={() => handleBlur("zoneId")}
          class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
        />
        {#if fieldErrors.zoneId}
          <p id="{uid}-zone-err" class="flex items-center gap-1.5 text-xs text-error">
            <Icon name="alert" size={13} />
            <span>{fieldErrors.zoneId}</span>
          </p>
        {/if}
      </div>
    </div>

    <!-- IP Version (3 mutually exclusive options -> visible radio group per modern-web-guidance `forms`) & TTL -->
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-[1fr_9rem]">
      <fieldset class="flex flex-col gap-1.5">
        <legend class="text-xs font-medium text-foreground">
          IP Family Filter
        </legend>
        <div class="grid grid-cols-3 gap-1.5 pt-0.5">
          {#each [
            { value: "", label: "Auto (A/AAAA)" },
            { value: "ipv4", label: "IPv4 (A)" },
            { value: "ipv6", label: "IPv6 (AAAA)" },
          ] as opt (opt.value)}
            <div class="relative flex">
              <input
                id="{uid}-ipv-{opt.value || 'auto'}"
                type="radio"
                name="ipVersion"
                value={opt.value}
                bind:group={ipVersion}
                class="peer sr-only"
              />
              <label
                for="{uid}-ipv-{opt.value || 'auto'}"
                class="flex h-9 w-full cursor-pointer items-center justify-center rounded-lg border border-border bg-sidebar px-2 text-center text-xs font-medium text-muted-foreground transition-colors peer-checked:border-ring peer-checked:bg-background peer-checked:text-foreground peer-checked:shadow-2xs peer-focus-visible:ring-2 peer-focus-visible:ring-ring/60 hover:text-foreground"
              >
                {opt.label}
              </label>
            </div>
          {/each}
        </div>
      </fieldset>

      <div class="flex flex-col gap-1">
        <label for="{uid}-ttl" class="text-xs font-medium text-foreground">
          TTL (seconds)
        </label>
        <input
          id="{uid}-ttl"
          name="ttl"
          type="text"
          inputmode="numeric"
          autocorrect="off"
          spellcheck="false"
          placeholder="300"
          bind:value={ttl}
          aria-invalid={fieldErrors.ttl ? "true" : "false"}
          aria-describedby={fieldErrors.ttl ? `${uid}-ttl-err` : undefined}
          oninput={() => handleInput("ttl")}
          onblur={() => handleBlur("ttl")}
          class="mt-auto h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm tabular-nums text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
        />
        {#if fieldErrors.ttl}
          <p id="{uid}-ttl-err" class="flex items-center gap-1 text-xs text-error">
            <Icon name="alert" size={12} />
            <span>{fieldErrors.ttl}</span>
          </p>
        {/if}
      </div>
    </div>

    <!-- AWS Credentials -->
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
      <div class="flex flex-col gap-1">
        <label for="{uid}-ak" class="text-xs font-medium text-foreground">
          AWS Access Key ID
        </label>
        <span id="{uid}-ak-hint" class="text-xs text-muted-foreground">
          IAM user key with <code class="font-mono">ChangeResourceRecordSets</code>.
        </span>
        <input
          id="{uid}-ak"
          name="accessKey"
          type="text"
          autocomplete="off"
          autocorrect="off"
          autocapitalize="none"
          spellcheck="false"
          placeholder="AKIAIOSFODNN7EXAMPLE"
          bind:value={accessKey}
          aria-invalid="false"
          aria-describedby="{uid}-ak-hint"
          class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
        />
      </div>

      <div class="flex flex-col gap-1">
        <div class="flex items-center justify-between gap-2">
          <label for="{uid}-sk" class="text-xs font-medium text-foreground">
            AWS Secret Access Key
          </label>
          {#if secretKey}
            <button
              type="button"
              aria-pressed={showSecret}
              aria-label="Show AWS secret key"
              onclick={() => (showSecret = !showSecret)}
              class="text-xs font-medium text-muted-foreground hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
            >
              {showSecret ? "Hide" : "Show"}
            </button>
          {/if}
        </div>
        <span id="{uid}-sk-hint" class="text-xs text-muted-foreground">
          {#if hasStoredSecret}
            Stored secret preserved when left blank.
          {:else}
            Used to sign Route53 SigV4 requests.
          {/if}
        </span>
        <input
          id="{uid}-sk"
          name="secretKey"
          type={showSecret ? "text" : "password"}
          autocomplete="new-password"
          autocorrect="off"
          autocapitalize="none"
          spellcheck="false"
          placeholder={hasStoredSecret
            ? "•••••••• (unchanged — enter new key to replace)"
            : "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
          bind:value={secretKey}
          aria-invalid="false"
          aria-describedby="{uid}-sk-hint"
          class="mt-0.5 h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
        />
      </div>
    </div>

    <!-- Enabled Switch -->
    <div class="flex items-center justify-between gap-3 rounded-lg border border-border bg-sidebar/55 px-3.5 py-2.5">
      <div class="min-w-0">
        <label for="{uid}-enabled" class="text-xs font-medium text-foreground">
          Rule Enabled
        </label>
        <p class="text-xs text-muted-foreground">
          Dispatch Route53 DNS updates automatically when <code class="font-mono">{iam.trim() || "{iam}"}</code> changes IP.
        </p>
      </div>
      <Switch id="{uid}-enabled" bind:checked={enabled} label="Enable Route53 DDNS rule" />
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
      {mode === "edit" ? "Save Changes" : "Create DDNS Rule"}
    </Button>
  {/snippet}
</Dialog>

<style>
  .who-validated-form :is(:user-invalid, [aria-invalid="true"]) {
    border-color: var(--error);
  }
</style>
