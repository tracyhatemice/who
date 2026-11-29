<script>
import Button from "../components/Button.svelte";
import Dialog from "../components/Dialog.svelte";
import Icon from "../components/Icon.svelte";
import { createRecord, updateRecord } from "../lib/api.js";
import { bumpDataVersion } from "../lib/state.svelte.js";
import { toast } from "../lib/toast.svelte.js";

let {
  open = $bindable(false),
  mode = "create",
  record = null,
  existingRecords = [],
  onsaved = undefined,
} = $props();

let iam = $state("");
let isAlias = $state(false);
let ip = $state("");
let members = $state([]);
let memberDraft = $state("");
let saving = $state(false);
let error = $state("");

const isEphemeralPrefill = $derived(
  mode === "create" && Boolean(record?.ephemeral),
);

// Reset form state whenever modal opens or target record changes
$effect(() => {
  if (!open) return;
  error = "";
  memberDraft = "";
  if ((mode === "edit" || mode === "create") && record) {
    iam = record.iam ?? "";
    isAlias = Boolean(record.isAlias);
    ip = record.ip ?? record.ips?.[0] ?? "";
    members = Array.isArray(record.alias) ? [...record.alias] : [];
  } else {
    iam = "";
    isAlias = false;
    ip = "";
    members = [];
  }
});

const availablePlainRecords = $derived(
  existingRecords
    .filter(
      (r) =>
        !r.isAlias &&
        r.iam !== iam.trim() &&
        !members.includes(r.iam),
    )
    .map((r) => r.iam),
);

function addMember(raw) {
  const clean = String(raw || "").trim();
  if (!clean) return;
  if (clean.includes("/") || /\s/.test(clean)) {
    error = "Member names cannot contain slashes or whitespace.";
    return;
  }
  if (clean === iam.trim()) {
    error = "An alias cannot reference itself.";
    return;
  }
  if (!members.includes(clean)) {
    members = [...members, clean];
  }
  memberDraft = "";
  error = "";
}

function removeMember(name) {
  members = members.filter((m) => m !== name);
}

function handleMemberKeydown(e) {
  if (e.key === "Enter" || e.key === ",") {
    e.preventDefault();
    addMember(memberDraft);
  } else if (e.key === "Backspace" && !memberDraft && members.length > 0) {
    members = members.slice(0, -1);
  }
}

async function handleSubmit(e) {
  e.preventDefault();
  if (saving) return;

  const cleanIam = iam.trim();
  if (!cleanIam) {
    error = "Enter an IAM record name.";
    return;
  }
  if (cleanIam.includes("/") || /\s/.test(cleanIam)) {
    error = "Record name cannot contain slashes or whitespace.";
    return;
  }

  let finalMembers = [...members];
  if (isAlias && memberDraft.trim()) {
    const pending = memberDraft.trim();
    if (!finalMembers.includes(pending)) {
      finalMembers.push(pending);
    }
    memberDraft = "";
  }

  if (isAlias && finalMembers.length === 0) {
    error = "Add at least one member record for an alias.";
    return;
  }

  saving = true;
  error = "";

  try {
    const payload = isAlias
      ? { iam: cleanIam, isAlias: true, alias: finalMembers }
      : { iam: cleanIam, isAlias: false, ip: ip.trim() };

    const saved =
      mode === "edit"
        ? await updateRecord(cleanIam, payload)
        : await createRecord(payload);

    toast.success(
      mode === "edit" ? `Updated ${cleanIam}` : `Created ${cleanIam}`,
    );
    bumpDataVersion();
    open = false;
    onsaved?.(saved);
  } catch (err) {
    error = err?.message || "Failed to save record.";
  } finally {
    saving = false;
  }
}
</script>

<Dialog
  bind:open
  size="md"
  title={mode === "edit"
    ? `Edit ${record?.iam ?? "record"}`
    : isEphemeralPrefill
      ? `Persist & Edit ${record.iam}`
      : "Create Record or Alias"}
  description={mode === "edit"
    ? "Update the stored IP address or reconfigure alias membership."
    : isEphemeralPrefill
      ? "Save this ephemeral in-memory record to SQLite and optionally update its IP or convert it into an alias."
      : "Register a persisted IAM host mapping or group multiple hosts under an alias."}
>
  <form id="record-modal-form" class="flex flex-col gap-4" onsubmit={handleSubmit}>
    <!-- Record Type Switcher -->
    <div class="grid grid-cols-2 gap-1 rounded-lg border border-border bg-sidebar p-1">
      <button
        type="button"
        onclick={() => {
          isAlias = false;
          error = "";
        }}
        class="flex h-8 items-center justify-center gap-1.5 rounded-md text-xs font-medium transition-colors {!isAlias
          ? 'bg-background text-foreground shadow-xs'
          : 'text-muted-foreground hover:text-foreground'}"
      >
        <Icon name="globe" size={14} />
        Plain Record
      </button>
      <button
        type="button"
        onclick={() => {
          isAlias = true;
          error = "";
        }}
        class="flex h-8 items-center justify-center gap-1.5 rounded-md text-xs font-medium transition-colors {isAlias
          ? 'bg-background text-foreground shadow-xs'
          : 'text-muted-foreground hover:text-foreground'}"
      >
        <Icon name="layers" size={14} />
        Alias Group
      </button>
    </div>

    <!-- IAM Name -->
    <div class="flex flex-col gap-1.5">
      <label for="record-iam-input" class="text-xs font-medium text-foreground">
        IAM Name
      </label>
      {#if mode === "edit"}
        <div
          class="flex h-9 items-center rounded-lg border border-border bg-muted/60 px-3 font-mono text-sm text-muted-foreground"
        >
          {iam}
        </div>
      {:else}
        <!-- svelte-ignore a11y_autofocus -->
        <input
          id="record-iam-input"
          type="text"
          autofocus={!record}
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          placeholder={isAlias ? "e.g. home-routers" : "e.g. openwrt-wan"}
          bind:value={iam}
          oninput={() => (error = "")}
          class="h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
        />
      {/if}
    </div>

    {#if !isAlias}
      <!-- Plain Record IP -->
      <div class="flex flex-col gap-1.5">
        <div class="flex items-center justify-between gap-2">
          <label for="record-ip-input" class="text-xs font-medium text-foreground">
            IPv4 or IPv6 Address
            <span class="font-normal text-muted-foreground">(optional)</span>
          </label>
          {#if ip}
            <button
              type="button"
              onclick={() => (ip = "")}
              class="text-xs text-muted-foreground hover:text-foreground"
            >
              Clear IP
            </button>
          {/if}
        </div>
        <!-- svelte-ignore a11y_autofocus -->
        <input
          id="record-ip-input"
          type="text"
          autofocus={mode === "edit" || isEphemeralPrefill}
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          placeholder="e.g. 203.0.113.10 or 2001:db8::1"
          bind:value={ip}
          oninput={() => (error = "")}
          class="h-9 w-full rounded-lg border border-input bg-background px-3 font-mono text-sm tabular-nums text-foreground shadow-2xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-ring focus:ring-2 focus:ring-ring/40"
        />
        <p class="text-xs text-muted-foreground">
          {#if mode === "edit"}
            Leave blank to clear the current IP without deleting the persisted record.
          {:else}
            Leave blank to create an empty record awaiting its first <code class="font-mono">/iam/&#123;name&#125;</code> update.
          {/if}
        </p>
      </div>
    {:else}
      <!-- Alias Members Chip Selector -->
      <div class="flex flex-col gap-1.5">
        <label for="alias-member-input" class="text-xs font-medium text-foreground">
          Member Records
        </label>
        <div
          class="flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border border-input bg-background px-2.5 py-1.5 focus-within:border-ring focus-within:ring-2 focus-within:ring-ring/40"
        >
          {#each members as member (member)}
            <span
              class="inline-flex items-center gap-1 rounded-md border border-border bg-secondary px-2 py-0.5 font-mono text-xs text-foreground"
            >
              {member}
              <button
                type="button"
                aria-label="Remove {member}"
                onclick={() => removeMember(member)}
                class="rounded text-muted-foreground hover:text-foreground"
              >
                <Icon name="x" size={12} />
              </button>
            </span>
          {/each}
          <input
            id="alias-member-input"
            type="text"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            placeholder={members.length ? "Add another member…" : "Type member name and press Enter…"}
            bind:value={memberDraft}
            onkeydown={handleMemberKeydown}
            class="h-6 min-w-[10rem] flex-1 bg-transparent font-mono text-xs text-foreground outline-none placeholder:font-sans placeholder:text-faint-foreground"
          />
          {#if memberDraft.trim()}
            <Button
              variant="secondary"
              size="xs"
              onclick={() => addMember(memberDraft)}
            >
              Add
            </Button>
          {/if}
        </div>
        <p class="text-xs text-muted-foreground">
          <code class="font-mono">/whois/&#123;alias&#125;</code> and touch files resolve member IPs in the exact order listed above.
        </p>

        {#if availablePlainRecords.length > 0}
          <div class="pt-1">
            <div class="pb-1.5 text-[11px] font-medium text-muted-foreground">
              Click to add existing hosts:
            </div>
            <div class="flex max-h-24 flex-wrap gap-1 overflow-y-auto">
              {#each availablePlainRecords as candidate (candidate)}
                <button
                  type="button"
                  onclick={() => addMember(candidate)}
                  class="inline-flex items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-xs text-muted-foreground transition-colors hover:border-input hover:bg-muted hover:text-foreground"
                >
                  <Icon name="plus" size={11} />
                  {candidate}
                </button>
              {/each}
            </div>
          </div>
        {/if}
      </div>
    {/if}

    {#if error}
      <div
        role="alert"
        class="flex items-start gap-2 rounded-lg border border-destructive/30 bg-[var(--badge-red-bg)] px-3 py-2 text-xs text-[var(--badge-red-fg)]"
      >
        <Icon name="alert" size={14} class="mt-0.5 shrink-0" />
        <span>{error}</span>
      </div>
    {/if}
  </form>

  {#snippet footer()}
    <Button onclick={() => (open = false)}>Cancel</Button>
    <Button
      type="submit"
      form="record-modal-form"
      variant="primary"
      loading={saving}
    >
      {mode === "edit"
        ? "Save Changes"
        : isEphemeralPrefill
          ? isAlias
            ? "Save as Alias"
            : "Persist & Save"
          : isAlias
            ? "Create Alias"
            : "Create Record"}
    </Button>
  {/snippet}
</Dialog>
