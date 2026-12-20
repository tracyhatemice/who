<script>
import { tick, untrack } from "svelte";
import ActionMenu from "../components/ActionMenu.svelte";
import Button from "../components/Button.svelte";
import Empty from "../components/Empty.svelte";
import Icon from "../components/Icon.svelte";
import PageHeader from "../components/PageHeader.svelte";
import Pagination from "../components/Pagination.svelte";
import Tag from "../components/Tag.svelte";
import {
  deleteSecret,
  exportBackup,
  getSettings,
  importBackup,
  listSecrets,
  listSessions,
  pruneLogsNow,
  revokeSession,
  updateSettings,
} from "../lib/api.js";
import {
  formatBytes,
  formatDateTime,
  formatNumber,
  formatRelative,
} from "../lib/format.js";
import { paginateSlice } from "../lib/pagination.js";
import {
  formatSecretSummary,
  hasMissingRequiredSecret,
  providerLabel,
} from "../lib/providers.js";
import {
  app,
  bumpDataVersion,
  setTheme,
  signOut,
} from "../lib/state.svelte.js";
import { confirmDialog, toast } from "../lib/toast.svelte.js";
import SecretDrawer from "./SecretDrawer.svelte";
import SecretModal from "./SecretModal.svelte";

const SECTIONS = [
  { id: "appearance", title: "Appearance", icon: "sun" },
  { id: "secrets", title: "Provider Secrets", icon: "key" },
  { id: "retention", title: "Data & Retention", icon: "server" },
  { id: "sessions", title: "Sign-In Sessions", icon: "shield" },
  { id: "backup", title: "Backup", icon: "download" },
];

const THEME_OPTIONS = [
  { value: "light", label: "Light", icon: "sun" },
  { value: "dark", label: "Dark", icon: "moon" },
  { value: "system", label: "System", icon: "monitor" },
];

const uid = $props.id();

let activeSection = $state(
  SECTIONS.some((s) => s.id === app.route.sub) ? app.route.sub : "appearance",
);

// Retention & DB Size State
let retentionFormEl = $state(null);
let savedSettings = $state(null);
let accessDays = $state("30");
let auditDays = $state("90");
let historyDays = $state("0");
let retentionTouched = $state({});
let retentionErrors = $state({});
let loadingSettings = $state(true);
let savingSettings = $state(false);
let pruning = $state(false);

// Provider Secrets State
let secrets = $state([]);
let secretsPage = $state(1);
let secretsPageSize = $state(25);
let loadingSecrets = $state(true);
let secretsError = $state("");
let deletingSecretId = $state(null);
let secretModalOpen = $state(false);
let secretModalMode = $state("create");
let secretModalItem = $state(null);
let selectedSecretId = $state(null);

const selectedSecret = $derived(
  secrets.find((s) => s.id === selectedSecretId) ?? null,
);

// Sessions State
let sessions = $state([]);
let sessionsPage = $state(1);
let sessionsPageSize = $state(25);
let loadingSessions = $state(true);
let sessionsError = $state("");
let revokingPrefix = $state(null);

const secretsPaged = $derived(
  paginateSlice(secrets, secretsPage, secretsPageSize),
);
const sessionsPaged = $derived(
  paginateSlice(sessions, sessionsPage, sessionsPageSize),
);

$effect(() => {
  if (secretsPage !== secretsPaged.page) {
    secretsPage = secretsPaged.page;
  }
});

$effect(() => {
  if (sessionsPage !== sessionsPaged.page) {
    sessionsPage = sessionsPaged.page;
  }
});

// Backup State
let includeSecrets = $state(false);
let exporting = $state(false);
let importMode = $state("merge");
let fileInputEl = $state(null);
let selectedFileName = $state("");
let parsedBackup = $state(null);
let fileParseError = $state("");
let importing = $state(false);

let reqSeq = 0;

$effect(() => {
  if (app.route.sub && SECTIONS.some((s) => s.id === app.route.sub)) {
    activeSection = app.route.sub;
  }
});

async function loadAll(preserveDirty = false) {
  const seq = ++reqSeq;
  if (!savedSettings) loadingSettings = true;
  if (!secrets.length) loadingSecrets = true;
  if (!sessions.length) loadingSessions = true;

  const [setRes, secRes, sessRes] = await Promise.allSettled([
    getSettings(),
    listSecrets(),
    listSessions(),
  ]);
  if (seq !== reqSeq) return;

  if (setRes.status === "fulfilled" && setRes.value) {
    const s = setRes.value;
    const wasDirty = preserveDirty && isRetentionDirty;
    savedSettings = s;
    if (!wasDirty) {
      accessDays = String(s.accessLogRetentionDays ?? 30);
      auditDays = String(s.auditLogRetentionDays ?? 90);
      historyDays = String(s.ipHistoryRetentionDays ?? 0);
      retentionTouched = {};
      retentionErrors = {};
    }
  }
  loadingSettings = false;

  if (secRes.status === "fulfilled" && secRes.value) {
    secrets = secRes.value.items ?? [];
    if (selectedSecretId !== null && !secrets.some((s) => s.id === selectedSecretId)) {
      selectedSecretId = null;
    }
    secretsError = "";
  } else if (secRes.status === "rejected") {
    secretsError = secRes.reason?.message || "Failed to load provider secrets.";
  }
  loadingSecrets = false;

  if (sessRes.status === "fulfilled" && sessRes.value) {
    const raw = sessRes.value.items ?? [];
    sessions = [...raw].sort((a, b) => Number(b.current) - Number(a.current));
    sessionsError = "";
  } else if (sessRes.status === "rejected") {
    sessionsError = sessRes.reason?.message || "Failed to load active sessions.";
  }
  loadingSessions = false;
}

$effect(() => {
  app.dataVersion;
  untrack(() => loadAll(true));
});

const isRetentionDirty = $derived.by(() => {
  if (!savedSettings) return false;
  return (
    String(accessDays).trim() !== String(savedSettings.accessLogRetentionDays) ||
    String(auditDays).trim() !== String(savedSettings.auditLogRetentionDays) ||
    String(historyDays).trim() !== String(savedSettings.ipHistoryRetentionDays)
  );
});

function validateDays(raw, label) {
  const trimmed = String(raw ?? "").trim();
  if (trimmed === "") return `Enter ${label} retention days (0 to keep forever).`;
  const n = Number(trimmed);
  if (!Number.isInteger(n) || n < 0 || n > 36500) {
    return "Enter a whole number of days between 0 and 36500.";
  }
  return "";
}

function checkField(field) {
  if (field === "access") return validateDays(accessDays, "access log");
  if (field === "audit") return validateDays(auditDays, "audit log");
  if (field === "history") return validateDays(historyDays, "IP history");
  return "";
}

function handleRetentionInput(field) {
  retentionTouched[field] = true;
  if (retentionErrors[field]) {
    const msg = checkField(field);
    if (!msg) {
      const next = { ...retentionErrors };
      delete next[field];
      retentionErrors = next;
    }
  }
}

function handleRetentionBlur(field) {
  if (!retentionTouched[field]) return;
  const msg = checkField(field);
  if (msg) {
    retentionErrors = { ...retentionErrors, [field]: msg };
  } else if (retentionErrors[field]) {
    const next = { ...retentionErrors };
    delete next[field];
    retentionErrors = next;
  }
}

function discardRetentionChanges() {
  if (!savedSettings) return;
  accessDays = String(savedSettings.accessLogRetentionDays);
  auditDays = String(savedSettings.auditLogRetentionDays);
  historyDays = String(savedSettings.ipHistoryRetentionDays);
  retentionTouched = {};
  retentionErrors = {};
}

async function handleSaveSettings(e) {
  e?.preventDefault?.();
  if (savingSettings) return;

  const errs = {};
  for (const f of ["access", "audit", "history"]) {
    const msg = checkField(f);
    if (msg) errs[f] = msg;
  }
  if (Object.keys(errs).length > 0) {
    retentionTouched = { access: true, audit: true, history: true };
    retentionErrors = errs;
    await tick();
    retentionFormEl?.querySelector('[aria-invalid="true"]')?.focus();
    return;
  }

  savingSettings = true;
  try {
    const updated = await updateSettings({
      accessLogRetentionDays: Number(String(accessDays).trim()),
      auditLogRetentionDays: Number(String(auditDays).trim()),
      ipHistoryRetentionDays: Number(String(historyDays).trim()),
    });
    savedSettings = updated;
    accessDays = String(updated.accessLogRetentionDays);
    auditDays = String(updated.auditLogRetentionDays);
    historyDays = String(updated.ipHistoryRetentionDays);
    retentionTouched = {};
    retentionErrors = {};
    toast.success("Saved retention settings");
    bumpDataVersion();
  } catch (err) {
    toast.error("Failed to save settings", err?.message);
  } finally {
    savingSettings = false;
  }
}

async function handlePruneNow() {
  if (pruning) return;
  if (isRetentionDirty) {
    const proceed = await confirmDialog({
      title: "Prune using currently saved policy?",
      description:
        "You have unsaved edits in the retention inputs above. Prune Now uses the policy currently saved in SQLite—save first if you want to apply your new day counts.",
      confirmText: "Prune with Saved Policy",
    });
    if (!proceed) return;
  }

  pruning = true;
  try {
    const res = await pruneLogsNow();
    if (savedSettings && typeof res?.dbSizeBytes === "number") {
      savedSettings = { ...savedSettings, dbSizeBytes: res.dbSizeBytes };
    }
    const totalRemoved =
      (res?.accessDeleted ?? 0) +
      (res?.auditDeleted ?? 0) +
      (res?.historyDeleted ?? 0) +
      (res?.sessionsDeleted ?? 0);

    toast.success(
      totalRemoved > 0
        ? `Pruned ${formatNumber(totalRemoved)} expired rows`
        : "Database already clean (0 expired rows)",
      `Access: ${formatNumber(res?.accessDeleted ?? 0)} · Audit: ${formatNumber(res?.auditDeleted ?? 0)} · History: ${formatNumber(res?.historyDeleted ?? 0)} · Sessions: ${formatNumber(res?.sessionsDeleted ?? 0)}`,
    );
    bumpDataVersion();
  } catch (err) {
    toast.error("Log prune failed", err?.message);
  } finally {
    pruning = false;
  }
}

async function handleRevokeSession(sess) {
  if (revokingPrefix) return;
  const ok = await confirmDialog({
    title: sess.current
      ? "Revoke your current session?"
      : `Revoke session ${sess.idPrefix}?`,
    description: sess.current
      ? "You will be signed out of this browser immediately."
      : `${sess.email || sess.sub} (${sess.ip || "unknown IP"}) will be signed out immediately.`,
    confirmText: sess.current ? "Revoke & Sign Out" : "Revoke Session",
    danger: true,
  });
  if (!ok) return;

  revokingPrefix = sess.idPrefix;
  try {
    await revokeSession(sess.idPrefix);
    if (sess.current) {
      await signOut();
      return;
    }
    sessions = sessions.filter((x) => x.idPrefix !== sess.idPrefix);
    toast.success(`Revoked session ${sess.idPrefix}`);
    bumpDataVersion();
  } catch (err) {
    toast.error("Failed to revoke session", err?.message);
  } finally {
    revokingPrefix = null;
  }
}

function openNewSecretModal() {
  secretModalMode = "create";
  secretModalItem = null;
  secretModalOpen = true;
}

function openEditSecretModal(sec) {
  secretModalMode = "edit";
  secretModalItem = sec;
  secretModalOpen = true;
}

function handleSecretRowKeydown(e, sec) {
  if (e.target !== e.currentTarget) return;
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    selectedSecretId = sec.id;
  }
}

function buildSecretMenuItems(sec, inUse, deleting) {
  return [
    {
      id: "inspect",
      label: "Inspect Details",
      icon: "key",
      onclick: () => (selectedSecretId = sec.id),
    },
    {
      id: "edit",
      label: "Edit",
      icon: "edit",
      disabled: deleting,
      onclick: () => openEditSecretModal(sec),
    },
    {
      id: "delete",
      label: "Delete Secret",
      icon: "trash",
      danger: true,
      dividerBefore: true,
      disabled: inUse || deleting,
      onclick: () => handleDeleteSecret(sec),
    },
  ];
}

async function handleDeleteSecret(sec) {
  if (sec.usageCount > 0) return;
  const ok = await confirmDialog({
    title: `Delete secret "${sec.name}"?`,
    description: `This permanently deletes the ${providerLabel(sec.provider)} credential "${sec.name}".`,
    confirmText: "Delete Secret",
    danger: true,
  });
  if (!ok) return;

  deletingSecretId = sec.id;
  try {
    await deleteSecret(sec.id);
    secrets = secrets.filter((x) => x.id !== sec.id);
    if (selectedSecretId === sec.id) {
      selectedSecretId = null;
    }
    toast.success(`Deleted secret ${sec.name}`);
    bumpDataVersion();
  } catch (err) {
    toast.error(`Failed to delete ${sec.name}`, err?.message);
  } finally {
    deletingSecretId = null;
  }
}

async function handleExportBackup() {
  if (exporting) return;
  exporting = true;
  try {
    const { blob, filename } = await exportBackup(includeSecrets);
    const dlUrl = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = dlUrl;
    link.download =
      filename ||
      (includeSecrets ? "who-backup-with-secrets.json" : "who-backup.json");
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(dlUrl), 2000);
    toast.success(
      "Exported configuration backup",
      includeSecrets ? "Secrets included (audit event recorded)" : "Secrets masked",
    );
    if (includeSecrets) bumpDataVersion();
  } catch (err) {
    toast.error("Couldn't export backup", err?.message);
  } finally {
    exporting = false;
  }
}

async function handleFileChange(e) {
  const file = e.currentTarget.files?.[0];
  parsedBackup = null;
  fileParseError = "";
  if (!file) {
    selectedFileName = "";
    return;
  }
  selectedFileName = file.name;
  try {
    const text = await file.text();
    const json = JSON.parse(text);
    if (!json || typeof json !== "object" || Array.isArray(json)) {
      throw new Error("Backup file must be a JSON object.");
    }
    const arrayKeys = ["who", "secrets", "ddns", "webhooks", "touch"];
    const hasBackupObj =
      "backup" in json &&
      json.backup !== null &&
      typeof json.backup === "object" &&
      !Array.isArray(json.backup);
    if ("backup" in json && !hasBackupObj) {
      throw new Error('Backup "backup" field must be a JSON object.');
    }
    const root = hasBackupObj ? json.backup : json;
    for (const key of arrayKeys) {
      if (root[key] !== undefined && root[key] !== null && !Array.isArray(root[key])) {
        throw new Error(`Backup "${key}" field must be an array.`);
      }
    }
    const hasRecognizedArrayKey = arrayKeys.some((key) => Array.isArray(root[key]));
    if (Object.keys(json).length > 0 && !hasRecognizedArrayKey && !(hasBackupObj && Object.keys(root).length === 0)) {
      throw new Error(
        'Unrecognized backup JSON: expected at least one of "who", "secrets", "ddns", "webhooks", or "touch" arrays.',
      );
    }
    parsedBackup = {
      who: Array.isArray(root.who) ? root.who : [],
      secrets: Array.isArray(root.secrets) ? root.secrets : [],
      ddns: Array.isArray(root.ddns) ? root.ddns : [],
      webhooks: Array.isArray(root.webhooks) ? root.webhooks : [],
      touch: Array.isArray(root.touch) ? root.touch : [],
    };
  } catch (err) {
    fileParseError = err?.message || "Selected file is not valid JSON.";
  }
}

function clearSelectedFile() {
  selectedFileName = "";
  parsedBackup = null;
  fileParseError = "";
  if (fileInputEl) fileInputEl.value = "";
}

async function handleImportSubmit(e) {
  e.preventDefault();
  if (importing || !parsedBackup) return;

  if (importMode === "replace") {
    const ok = await confirmDialog({
      title: "Replace all configuration?",
      description:
        "Replace all mode permanently deletes all existing IAM records, tokens, provider secrets, DDNS rules, webhooks, and touch files before importing this file.",
      confirmText: "Replace All Configuration",
      danger: true,
    });
    if (!ok) return;
  }

  importing = true;
  try {
    const res = await importBackup(importMode, parsedBackup);
    toast.success(
      `Imported backup (${res.mode})`,
      `${formatNumber(res.whoCount)} records · ${formatNumber(res.secretCount ?? 0)} secrets · ${formatNumber(res.ddnsCount)} DDNS · ${formatNumber(res.webhookCount)} webhooks · ${formatNumber(res.touchCount)} touch`,
    );
    clearSelectedFile();
    bumpDataVersion();
  } catch (err) {
    toast.error("Backup import failed", err?.message);
  } finally {
    importing = false;
  }
}

function jumpToSection(id) {
  activeSection = id;
  if (typeof history !== "undefined") {
    history.replaceState(null, "", `#/settings/${id}`);
  }
  const el = document.getElementById(`settings-${id}`);
  const reduceMotion =
    typeof window !== "undefined" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  el?.scrollIntoView({
    behavior: reduceMotion ? "auto" : "smooth",
    block: "start",
  });
}

function summarizeUserAgent(ua) {
  if (!ua) return "Unknown browser";
  const browser =
    /Edg\/([\d.]+)/.exec(ua)?.[0]?.replace("Edg/", "Edge ") ||
    /Firefox\/([\d.]+)/.exec(ua)?.[0]?.replace("/", " ") ||
    /Chrome\/([\d.]+)/.exec(ua)?.[0]?.replace("/", " ") ||
    (/Safari\//.test(ua) && /Version\/([\d.]+)/.exec(ua)
      ? `Safari ${/Version\/([\d.]+)/.exec(ua)[1]}`
      : "");
  const os = /Windows/.test(ua)
    ? "Windows"
    : /Mac OS X/.test(ua)
      ? "macOS"
      : /Android/.test(ua)
        ? "Android"
        : /iPhone|iPad/.test(ua)
          ? "iOS"
          : /Linux/.test(ua)
            ? "Linux"
            : "";
  if (browser && os) return `${browser} on ${os}`;
  return browser || os || ua.slice(0, 48);
}
</script>

<PageHeader
  title="Settings"
  description="Provider secrets, log retention policies, active admin sessions, and config.json-compatible backups."
/>

<div class="relative flex flex-col gap-6 px-4 pt-5 pb-24 md:px-6 lg:flex-row lg:items-start lg:gap-10">
  <!-- Cap-Style Section Sidebar Nav -->
  <nav
    aria-label="Settings sections"
    class="w-full shrink-0 lg:sticky lg:top-16 lg:w-48"
  >
    <ul class="flex gap-1 overflow-x-auto pb-1 lg:flex-col lg:overflow-visible lg:pb-0">
      {#each SECTIONS as s (s.id)}
        <li class="shrink-0">
          <a
            href="#/settings/{s.id}"
            aria-current={activeSection === s.id ? "true" : undefined}
            onclick={(e) => {
              e.preventDefault();
              jumpToSection(s.id);
            }}
            class="flex h-8.5 items-center gap-2 rounded-lg px-2.5 text-sm font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/60 {activeSection === s.id
              ? 'bg-nav-active text-foreground'
              : 'text-muted-foreground hover:bg-nav-hover hover:text-foreground'}"
          >
            <Icon name={s.icon} size={15} />
            <span>{s.title}</span>
            {#if s.id === "retention" && isRetentionDirty}
              <span
                class="ms-auto size-2 rounded-full bg-ring"
                aria-hidden="true"
              ></span>
              <span class="sr-only">(unsaved changes)</span>
            {/if}
          </a>
        </li>
      {/each}
    </ul>
  </nav>

  <!-- Main Section Stack -->
  <div class="flex min-w-0 max-w-3xl flex-1 flex-col gap-6">
    <!-- 1. Appearance -->
    <section
      id="settings-appearance"
      aria-labelledby="{uid}-appearance-h"
      class="scroll-mt-16 overflow-hidden rounded-xl border border-border bg-card shadow-panel"
    >
      <div class="border-b border-border px-5 py-4">
        <h2 id="{uid}-appearance-h" class="text-sm font-semibold text-foreground">
          Appearance
        </h2>
        <p class="mt-0.5 text-xs text-muted-foreground">
          Choose how the dashboard renders across light and dark color schemes.
        </p>
      </div>

      <div class="px-5 py-4">
        <fieldset class="flex flex-col gap-2.5 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <legend class="text-sm font-medium text-foreground">Theme</legend>
            <p class="text-xs text-muted-foreground">
              Currently rendering <span class="font-medium text-foreground">{app.resolvedTheme}</span> mode.
            </p>
          </div>

          <div class="grid grid-cols-3 gap-1.5 rounded-lg border border-border bg-sidebar p-1 sm:w-72">
            {#each THEME_OPTIONS as opt (opt.value)}
              <div class="relative flex">
                <input
                  id="{uid}-theme-{opt.value}"
                  type="radio"
                  name="who-theme"
                  value={opt.value}
                  checked={app.theme === opt.value}
                  onchange={() => setTheme(opt.value)}
                  class="peer sr-only"
                />
                <label
                  for="{uid}-theme-{opt.value}"
                  class="flex h-8 w-full cursor-pointer items-center justify-center gap-1.5 rounded-md px-2.5 text-xs font-medium text-muted-foreground transition-colors peer-checked:bg-background peer-checked:text-foreground peer-checked:shadow-2xs peer-checked:ring-1 peer-checked:ring-inset peer-checked:ring-border peer-focus-visible:ring-2 peer-focus-visible:ring-ring/60 hover:text-foreground"
                >
                  <Icon name={opt.icon} size={13.5} />
                  <span>{opt.label}</span>
                </label>
              </div>
            {/each}
          </div>
        </fieldset>
      </div>
    </section>

    <!-- 1b. Provider Secrets -->
    <section
      id="settings-secrets"
      aria-labelledby="{uid}-secrets-h"
      class="scroll-mt-16 overflow-hidden rounded-xl border border-border bg-card shadow-panel"
    >
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-4">
        <div>
          <h2 id="{uid}-secrets-h" class="text-sm font-semibold text-foreground">
            Provider Secrets
          </h2>
          <p class="mt-0.5 text-xs text-muted-foreground">
            Reusable DNS provider API keys and tokens shared across DDNS rules.
          </p>
        </div>

        <Button variant="primary" size="sm" onclick={openNewSecretModal}>
          <Icon name="plus" size={14} />
          New Secret
        </Button>
      </div>

      {#if loadingSecrets && secrets.length === 0}
        <div class="p-5" aria-busy="true">
          <div class="flex flex-col gap-2.5">
            {#each [1, 2] as idx (idx)}
              <div class="h-11 rounded-lg bg-muted"></div>
            {/each}
          </div>
        </div>
      {:else if secretsError && secrets.length === 0}
        <Empty icon="alert" title="Couldn't load provider secrets">
          {secretsError}
          {#snippet action()}
            <Button onclick={() => loadAll(true)}>Retry</Button>
          {/snippet}
        </Empty>
      {:else if secrets.length === 0}
        <Empty icon="key" title="No provider secrets saved">
          Save DNS provider credentials once and reuse them across multiple DDNS rules.
          {#snippet action()}
            <Button variant="primary" onclick={openNewSecretModal}>
              <Icon name="plus" size={14} />
              Create Secret
            </Button>
          {/snippet}
        </Empty>
      {:else}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div
          tabindex="0"
          role="region"
          aria-label="Saved provider secrets"
          class="who-table-region who-table-region-compact overflow-x-auto outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
        >
          <table class="who-table text-left text-sm">
            <caption class="sr-only">Saved provider secrets</caption>
            <thead class="border-b border-border bg-sidebar/75 text-xs font-medium text-muted-foreground">
              <tr>
                <th scope="col" class="px-4 py-2.5 font-medium">Name</th>
                <th scope="col" class="w-[112px] px-2.5 py-2.5 font-medium">Provider</th>
                <th scope="col" class="w-[32%] px-2.5 py-2.5 font-medium">Credentials</th>
                <th scope="col" class="w-[84px] who-col-med px-2.5 py-2.5 font-medium">Used By</th>
                <th scope="col" class="w-[114px] who-col-actions pl-2 pr-4 py-2.5 text-right font-medium">Actions</th>
              </tr>
            </thead>
            <tbody>
              {#each secretsPaged.items as sec (sec.id)}
                {@const inUse = (sec.usageCount ?? 0) > 0}
                {@const missingSecret = hasMissingRequiredSecret(sec)}
                {@const deleting = deletingSecretId === sec.id}
                {@const summary = formatSecretSummary(sec)}
                <tr
                  tabindex="0"
                  aria-label="Inspect secret {sec.name}"
                  onclick={() => (selectedSecretId = sec.id)}
                  onkeydown={(e) => handleSecretRowKeydown(e, sec)}
                  class="cursor-pointer transition-colors hover:bg-muted/35 focus-visible:bg-muted/45 focus-visible:outline-none"
                >
                  <th scope="row" data-col="Name" class="who-slot-primary px-4 py-3 font-mono text-xs font-semibold text-foreground">
                    <div class="flex min-w-0 items-center gap-1.5">
                      <Icon name="key" size={13} class="shrink-0 text-muted-foreground" />
                      <span class="min-w-0 truncate" title={sec.name}>{sec.name}</span>
                    </div>
                  </th>

                  <td data-col="Provider" class="who-slot-meta px-2.5 py-3 whitespace-nowrap">
                    <Tag tone="brand">{providerLabel(sec.provider)}</Tag>
                  </td>

                  <td data-col="Credentials" class="who-slot-secondary px-2.5 py-3">
                    <div class="flex min-w-0 flex-nowrap items-center gap-1.5">
                      <span class="min-w-0 truncate font-mono text-xs text-muted-foreground" title={summary}>
                        {summary}
                      </span>
                      {#if missingSecret}
                        <Tag tone="warning" dot class="shrink-0">Needs secret</Tag>
                      {/if}
                    </div>
                  </td>

                  <td data-col="Used By" class="who-col-med px-2.5 py-3 whitespace-nowrap">
                    {#if inUse}
                      <Tag tone="outline" class="tabular-nums">
                        {formatNumber(sec.usageCount)} {sec.usageCount === 1 ? "rule" : "rules"}
                      </Tag>
                    {:else}
                      <span class="text-xs text-faint-foreground">Unused</span>
                    {/if}
                  </td>

                  <td
                    data-col="Actions"
                    class="who-slot-trail who-col-actions pl-2 pr-4 py-3 text-right whitespace-nowrap"
                    onclick={(e) => e.stopPropagation()}
                  >
                    <div class="who-actions-desktop">
                      <Button
                        variant="ghost"
                        size="xs"
                        disabled={deleting}
                        aria-label="Edit secret {sec.name}"
                        onclick={() => openEditSecretModal(sec)}
                      >
                        <Icon name="edit" size={12.5} />
                        Edit
                      </Button>

                      <span
                        title={inUse
                          ? `Used by ${sec.usageCount} DDNS ${sec.usageCount === 1 ? "rule" : "rules"} — reassign or delete those rules first`
                          : `Delete secret ${sec.name}`}
                      >
                        <Button
                          variant="danger-ghost"
                          size="xs"
                          icon
                          leadingIcon="trash"
                          iconSize={13.5}
                          loading={deleting}
                          disabled={inUse || deleting}
                          aria-label="Delete secret {sec.name}"
                          onclick={() => handleDeleteSecret(sec)}
                        />
                      </span>
                    </div>

                    <div class="who-actions-compact">
                      <ActionMenu
                        label="Actions for secret {sec.name}"
                        items={buildSecretMenuItems(sec, inUse, deleting)}
                      />
                    </div>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>

        {#if secretsPaged.total > secretsPaged.pageSize || secretsPageSize > 25}
          <div class="border-t border-border bg-sidebar/35 px-5 py-2.5">
            <Pagination
              total={secretsPaged.total}
              page={secretsPaged.page}
              pageSize={secretsPaged.pageSize}
              compact
              onpagechange={(nextPage) => (secretsPage = nextPage)}
              onpagesizechange={(nextSize) => {
                secretsPageSize = nextSize;
                secretsPage = 1;
              }}
            />
          </div>
        {/if}
      {/if}
    </section>

    <!-- 2. Data & Retention -->
    <section
      id="settings-retention"
      aria-labelledby="{uid}-retention-h"
      class="scroll-mt-16 overflow-hidden rounded-xl border border-border bg-card shadow-panel"
    >
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-4">
        <div>
          <h2 id="{uid}-retention-h" class="text-sm font-semibold text-foreground">
            Data &amp; Retention
          </h2>
          <p class="mt-0.5 text-xs text-muted-foreground">
            Configure automatic SQLite log pruning windows (`0` retains indefinitely).
          </p>
        </div>

        <div class="flex items-center gap-2 rounded-lg border border-border bg-sidebar px-3 py-1.5 text-xs tabular-nums">
          <Icon name="server" size={14} class="text-muted-foreground" />
          <span class="text-muted-foreground">SQLite DB:</span>
          <span class="font-mono font-semibold text-foreground">
            {loadingSettings ? "…" : formatBytes(savedSettings?.dbSizeBytes ?? 0)}
          </span>
        </div>
      </div>

      <form
        bind:this={retentionFormEl}
        id="{uid}-retention-form"
        novalidate
        onsubmit={handleSaveSettings}
        class="who-validated-form divide-y divide-border"
      >
        <!-- Access Log Retention -->
        <div class="flex flex-col gap-2 px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
          <div class="min-w-0 flex-1">
            <label for="{uid}-access-days" class="text-sm font-medium text-foreground">
              Access log retention (days)
            </label>
            <p id="{uid}-access-hint" class="text-xs text-muted-foreground">
              Applies to <code class="font-mono">access_logs</code> (<code class="font-mono">/whoami</code>, <code class="font-mono">/iam</code>, <code class="font-mono">/whois</code>).
            </p>
            {#if retentionErrors.access}
              <p id="{uid}-access-err" class="mt-1 flex items-center gap-1 text-xs text-error">
                <Icon name="alert" size={12.5} />
                <span>{retentionErrors.access}</span>
              </p>
            {/if}
          </div>

          <input
            id="{uid}-access-days"
            name="access_log_retention_days"
            type="text"
            inputmode="numeric"
            autocorrect="off"
            spellcheck="false"
            bind:value={accessDays}
            aria-invalid={retentionErrors.access ? "true" : "false"}
            aria-describedby={retentionErrors.access
              ? `${uid}-access-hint ${uid}-access-err`
              : `${uid}-access-hint`}
            oninput={() => handleRetentionInput("access")}
            onblur={() => handleRetentionBlur("access")}
            class="h-9 w-28 shrink-0 rounded-lg border border-input bg-background px-3 font-mono text-sm tabular-nums text-foreground shadow-2xs outline-none focus:border-ring focus:ring-2 focus:ring-ring/40"
          />
        </div>

        <!-- Audit Log Retention -->
        <div class="flex flex-col gap-2 px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
          <div class="min-w-0 flex-1">
            <label for="{uid}-audit-days" class="text-sm font-medium text-foreground">
              Audit log retention (days)
            </label>
            <p id="{uid}-audit-hint" class="text-xs text-muted-foreground">
              Applies to <code class="font-mono">audit_logs</code> (admin changes, OIDC sign-ins, exports).
            </p>
            {#if retentionErrors.audit}
              <p id="{uid}-audit-err" class="mt-1 flex items-center gap-1 text-xs text-error">
                <Icon name="alert" size={12.5} />
                <span>{retentionErrors.audit}</span>
              </p>
            {/if}
          </div>

          <input
            id="{uid}-audit-days"
            name="audit_log_retention_days"
            type="text"
            inputmode="numeric"
            autocorrect="off"
            spellcheck="false"
            bind:value={auditDays}
            aria-invalid={retentionErrors.audit ? "true" : "false"}
            aria-describedby={retentionErrors.audit
              ? `${uid}-audit-hint ${uid}-audit-err`
              : `${uid}-audit-hint`}
            oninput={() => handleRetentionInput("audit")}
            onblur={() => handleRetentionBlur("audit")}
            class="h-9 w-28 shrink-0 rounded-lg border border-input bg-background px-3 font-mono text-sm tabular-nums text-foreground shadow-2xs outline-none focus:border-ring focus:ring-2 focus:ring-ring/40"
          />
        </div>

        <!-- IP History Retention -->
        <div class="flex flex-col gap-2 px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
          <div class="min-w-0 flex-1">
            <label for="{uid}-history-days" class="text-sm font-medium text-foreground">
              IP &amp; delivery history retention (days)
            </label>
            <p id="{uid}-history-hint" class="text-xs text-muted-foreground">
              Applies to <code class="font-mono">ip_history</code> transitions plus linked and standalone <code class="font-mono">delivery_logs</code>.
            </p>
            {#if retentionErrors.history}
              <p id="{uid}-history-err" class="mt-1 flex items-center gap-1 text-xs text-error">
                <Icon name="alert" size={12.5} />
                <span>{retentionErrors.history}</span>
              </p>
            {/if}
          </div>

          <input
            id="{uid}-history-days"
            name="ip_history_retention_days"
            type="text"
            inputmode="numeric"
            autocorrect="off"
            spellcheck="false"
            bind:value={historyDays}
            aria-invalid={retentionErrors.history ? "true" : "false"}
            aria-describedby={retentionErrors.history
              ? `${uid}-history-hint ${uid}-history-err`
              : `${uid}-history-hint`}
            oninput={() => handleRetentionInput("history")}
            onblur={() => handleRetentionBlur("history")}
            class="h-9 w-28 shrink-0 rounded-lg border border-input bg-background px-3 font-mono text-sm tabular-nums text-foreground shadow-2xs outline-none focus:border-ring focus:ring-2 focus:ring-ring/40"
          />
        </div>

        <!-- Retention Actions -->
        <div class="flex flex-wrap items-center justify-between gap-2 bg-sidebar/45 px-5 py-3">
          <Button
            variant="secondary"
            size="sm"
            leadingIcon="trash"
            iconSize={13.5}
            loading={pruning}
            onclick={handlePruneNow}
          >
            Prune Now
          </Button>

          <div class="flex items-center gap-2">
            {#if isRetentionDirty}
              <Button variant="ghost" size="sm" onclick={discardRetentionChanges}>
                Discard
              </Button>
            {/if}
            <Button
              type="submit"
              variant="primary"
              size="sm"
              loading={savingSettings}
            >
              Save
            </Button>
          </div>
        </div>
      </form>
    </section>

    <!-- 3. Sign-In Sessions -->
    <section
      id="settings-sessions"
      aria-labelledby="{uid}-sessions-h"
      class="scroll-mt-16 overflow-hidden rounded-xl border border-border bg-card shadow-panel"
    >
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-4">
        <div>
          <h2 id="{uid}-sessions-h" class="text-sm font-semibold text-foreground">
            Sign-In Sessions
          </h2>
          <p class="mt-0.5 text-xs text-muted-foreground">
            Active OIDC administrator browser sessions stored in SQLite.
          </p>
        </div>

        <Button variant="secondary" size="sm" onclick={() => signOut()}>
          <Icon name="logout" size={13.5} />
          Sign out
        </Button>
      </div>

      {#if loadingSessions && sessions.length === 0}
        <div class="flex flex-col gap-3 p-5" aria-busy="true">
          {#each [1, 2] as idx (idx)}
            <div class="h-14 rounded-lg bg-muted"></div>
          {/each}
        </div>
      {:else if sessionsError && sessions.length === 0}
        <Empty icon="alert" title="Couldn't load sessions">
          {sessionsError}
          {#snippet action()}
            <Button onclick={() => loadAll(true)}>Retry</Button>
          {/snippet}
        </Empty>
      {:else if sessions.length === 0}
        <Empty icon="shield" title="No active sessions">
          Active OIDC sign-in sessions appear here.
        </Empty>
      {:else}
        <ul class="divide-y divide-border" aria-label="Active OIDC sessions">
          {#each sessionsPaged.items as sess (sess.idPrefix)}
            <li class="flex flex-wrap items-center justify-between gap-3 px-5 py-3.5">
              <div class="flex min-w-0 flex-1 items-start gap-3">
                <span
                  aria-hidden="true"
                  class="mt-0.5 grid size-9 shrink-0 place-items-center rounded-lg bg-sidebar text-muted-foreground ring-1 ring-border"
                >
                  <Icon name="monitor" size={16} />
                </span>

                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-2">
                    <span class="truncate text-sm font-medium text-foreground">
                      {sess.email || sess.name || sess.sub}
                    </span>
                    {#if sess.current}
                      <Tag tone="brand" dot>Current</Tag>
                    {/if}
                    <code class="rounded bg-sidebar px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">
                      {sess.idPrefix}
                    </code>
                  </div>

                  <div
                    class="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs tabular-nums text-muted-foreground"
                    title={sess.userAgent}
                  >
                    <span>{summarizeUserAgent(sess.userAgent)}</span>
                    {#if sess.ip}
                      <span aria-hidden="true">·</span>
                      <code class="font-mono text-[11.5px]">{sess.ip}</code>
                    {/if}
                    <span aria-hidden="true">·</span>
                    <span title="Last seen {formatDateTime(sess.lastSeenAt)}">
                      seen {formatRelative(sess.lastSeenAt)}
                    </span>
                  </div>
                </div>
              </div>

              <Button
                variant={sess.current ? "ghost" : "danger-ghost"}
                size="xs"
                loading={revokingPrefix === sess.idPrefix}
                aria-label="Revoke session {sess.idPrefix}"
                onclick={() => handleRevokeSession(sess)}
              >
                Revoke
              </Button>
            </li>
          {/each}
        </ul>

        {#if sessionsPaged.total > sessionsPaged.pageSize || sessionsPageSize > 25}
          <div class="border-t border-border bg-sidebar/35 px-5 py-2.5">
            <Pagination
              total={sessionsPaged.total}
              page={sessionsPaged.page}
              pageSize={sessionsPaged.pageSize}
              compact
              onpagechange={(nextPage) => (sessionsPage = nextPage)}
              onpagesizechange={(nextSize) => {
                sessionsPageSize = nextSize;
                sessionsPage = 1;
              }}
            />
          </div>
        {/if}
      {/if}
    </section>

    <!-- 4. Backup (Export & Import) -->
    <section
      id="settings-backup"
      aria-labelledby="{uid}-backup-h"
      class="scroll-mt-16 overflow-hidden rounded-xl border border-border bg-card shadow-panel"
    >
      <div class="border-b border-border px-5 py-4">
        <h2 id="{uid}-backup-h" class="text-sm font-semibold text-foreground">
          Backup
        </h2>
        <p class="mt-0.5 text-xs text-muted-foreground">
          Export or import <code class="font-mono">config.json</code>-compatible snapshots (<code class="font-mono">who</code>, <code class="font-mono">secrets</code>, <code class="font-mono">ddns</code>, <code class="font-mono">webhooks</code>, <code class="font-mono">touch</code>).
        </p>
      </div>

      <div class="divide-y divide-border">
        <!-- Export JSON -->
        <div class="flex flex-col gap-3 px-5 py-4">
          <div>
            <h3 class="text-sm font-medium text-foreground">Export Configuration</h3>
            <p class="text-xs text-muted-foreground">
              Download all persisted IAM records, aliases, provider secrets, DDNS rules, webhooks, and touch files as JSON.
            </p>
          </div>

          <div class="flex items-start gap-2.5">
            <input
              id="{uid}-include-secrets"
              type="checkbox"
              bind:checked={includeSecrets}
              class="mt-0.5 size-4 rounded border-input accent-[var(--ring)]"
            />
            <div class="flex flex-col gap-0.5">
              <label for="{uid}-include-secrets" class="text-xs font-medium text-foreground">
                Include secrets (DDNS provider secrets &amp; webhook headers)
              </label>
              <span class="text-xs text-muted-foreground">
                {#if includeSecrets}
                  Plaintext DNS provider secrets and custom webhook header values will be written to the file and recorded in the Audit Log.
                {:else}
                  When unchecked, secrets are safely masked as <code class="font-mono">••••••••</code>.
                {/if}
              </span>
            </div>
          </div>

          <div>
            <Button
              variant="secondary"
              size="sm"
              leadingIcon="download"
              iconSize={14}
              loading={exporting}
              onclick={handleExportBackup}
            >
              Export JSON
            </Button>
          </div>
        </div>

        <!-- Import JSON -->
        <form onsubmit={handleImportSubmit} class="flex flex-col gap-4 px-5 py-4">
          <div>
            <h3 class="text-sm font-medium text-foreground">Import Configuration</h3>
            <p class="text-xs text-muted-foreground">
              Restore a <code class="font-mono">who-backup.json</code> or legacy <code class="font-mono">config.json</code> file into SQLite and live memory.
            </p>
          </div>

          <!-- Merge vs Replace all radio group -->
          <fieldset class="flex flex-col gap-2">
            <legend class="text-xs font-medium text-foreground">Import Mode</legend>
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <div class="relative flex">
                <input
                  id="{uid}-mode-merge"
                  type="radio"
                  name="backupImportMode"
                  value="merge"
                  bind:group={importMode}
                  class="peer sr-only"
                />
                <label
                  for="{uid}-mode-merge"
                  class="flex w-full cursor-pointer flex-col gap-0.5 rounded-lg border border-border bg-sidebar/55 p-3 transition-colors peer-checked:border-ring peer-checked:bg-background peer-focus-visible:ring-2 peer-focus-visible:ring-ring/60"
                >
                  <span class="text-xs font-semibold text-foreground">Merge</span>
                  <span class="text-xs text-muted-foreground">
                    Upsert imported records and rules while keeping existing entries intact.
                  </span>
                </label>
              </div>

              <div class="relative flex">
                <input
                  id="{uid}-mode-replace"
                  type="radio"
                  name="backupImportMode"
                  value="replace"
                  bind:group={importMode}
                  class="peer sr-only"
                />
                <label
                  for="{uid}-mode-replace"
                  class="flex w-full cursor-pointer flex-col gap-0.5 rounded-lg border border-border bg-sidebar/55 p-3 transition-colors peer-checked:border-destructive peer-checked:bg-background peer-focus-visible:ring-2 peer-focus-visible:ring-ring/60"
                >
                  <span class="text-xs font-semibold text-foreground">Replace all</span>
                  <span class="text-xs text-muted-foreground">
                    Delete all existing records and integrations before applying the backup.
                  </span>
                </label>
              </div>
            </div>
          </fieldset>

          <!-- JSON File Picker -->
          <div class="flex flex-col gap-1.5">
            <label for="{uid}-backup-file" class="text-xs font-medium text-foreground">
              Backup JSON File
            </label>
            <input
              bind:this={fileInputEl}
              id="{uid}-backup-file"
              type="file"
              accept=".json,application/json"
              onchange={handleFileChange}
              class="block w-full text-xs text-muted-foreground file:me-3 file:rounded-lg file:border file:border-border file:bg-sidebar file:px-3 file:py-1.5 file:text-xs file:font-medium file:text-foreground hover:file:bg-muted"
            />
          </div>

          {#if fileParseError}
            <div
              role="alert"
              class="flex items-start gap-2 rounded-lg border border-destructive/30 bg-[var(--badge-red-bg)] px-3 py-2 text-xs text-[var(--badge-red-fg)]"
            >
              <Icon name="alert" size={14} class="mt-0.5 shrink-0" />
              <span>{fileParseError}</span>
            </div>
          {:else if parsedBackup}
            <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-sidebar/60 px-3.5 py-2.5 text-xs tabular-nums">
              <div class="flex flex-wrap items-center gap-2">
                <Tag tone="success" dot>Ready</Tag>
                <span class="font-mono font-medium text-foreground">{selectedFileName}</span>
                <span class="text-muted-foreground">
                  — {formatNumber(parsedBackup.who.length)} records · {formatNumber(parsedBackup.secrets.length)} secrets · {formatNumber(parsedBackup.ddns.length)} DDNS · {formatNumber(parsedBackup.webhooks.length)} webhooks · {formatNumber(parsedBackup.touch.length)} touch
                </span>
              </div>
              <Button variant="ghost" size="xs" onclick={clearSelectedFile}>
                Clear
              </Button>
            </div>
          {/if}

          <div>
            <Button
              type="submit"
              variant={importMode === "replace" ? "danger" : "primary"}
              size="sm"
              disabled={!parsedBackup}
              leadingIcon="upload"
              iconSize={14}
              loading={importing}
            >
              {importMode === "replace" ? "Replace All from JSON" : "Import JSON"}
            </Button>
          </div>
        </form>
      </div>
    </section>
  </div>
</div>

<!-- Sticky Unsaved-Changes Save Bar -->
{#if isRetentionDirty}
  <div
    role="region"
    aria-label="Unsaved retention changes"
    class="sticky-save-bar sticky bottom-3 z-30 mx-4 mb-3 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-popover/95 px-4 py-2.5 text-popover-foreground shadow-overlay backdrop-blur-xs md:mx-6"
  >
    <div class="flex items-center gap-2 text-xs font-medium text-foreground">
      <span class="size-2 rounded-full bg-ring" aria-hidden="true"></span>
      <span>You have unsaved retention policy changes.</span>
    </div>

    <div class="flex items-center gap-2">
      <Button variant="ghost" size="sm" onclick={discardRetentionChanges}>
        Discard
      </Button>
      <Button
        variant="primary"
        size="sm"
        loading={savingSettings}
        onclick={handleSaveSettings}
      >
        Save Changes
      </Button>
    </div>
  </div>
{/if}

<SecretModal
  bind:open={secretModalOpen}
  mode={secretModalMode}
  secret={secretModalItem}
/>

<SecretDrawer
  secret={selectedSecret}
  deleting={selectedSecret ? deletingSecretId === selectedSecret.id : false}
  onclose={() => (selectedSecretId = null)}
  onedit={(sec) => openEditSecretModal(sec)}
  ondelete={(sec) => handleDeleteSecret(sec)}
/>

<style>
  .who-validated-form :is(:user-invalid, [aria-invalid="true"]) {
    border-color: var(--error);
  }

  @media (prefers-reduced-motion: no-preference) {
    .sticky-save-bar {
      animation: savebar-in 180ms cubic-bezier(0.23, 1, 0.32, 1) both;
    }
  }

  @keyframes savebar-in {
    from {
      opacity: 0;
      transform: translateY(8px);
    }
  }
</style>
