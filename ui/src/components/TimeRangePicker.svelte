<script module>
export const DEFAULT_PRESETS = [
  { id: "1h", label: "Last 1 hour", shortLabel: "1h" },
  { id: "24h", label: "Last 24 hours", shortLabel: "24h" },
  { id: "7d", label: "Last 7 days", shortLabel: "7d" },
  { id: "30d", label: "Last 30 days", shortLabel: "30d" },
  { id: "all", label: "All time", shortLabel: "All time" },
];

const PRESET_MS = {
  "1h": 3_600_000,
  "24h": 86_400_000,
  "7d": 7 * 86_400_000,
  "30d": 30 * 86_400_000,
};
</script>

<script>
import { formatBucketTime } from "../lib/format.js";
import {
  bindAnchoredPosition,
  clearAnchoredPosition,
  positionAnchoredPopover,
} from "../lib/topLayer.js";
import Button from "./Button.svelte";
import Icon from "./Icon.svelte";

let {
  range = $bindable("24h"),
  customRange = $bindable(null),
  presets = DEFAULT_PRESETS,
  defaultRange = "24h",
  onchange = undefined,
} = $props();

const uid = $props.id();
const panelId = $derived(`${uid}-time-panel`);
const startInputId = $derived(`${uid}-start`);
const endInputId = $derived(`${uid}-end`);
const anchorName = $derived(`--who-anchor-${uid.replace(/[^a-zA-Z0-9_-]/g, "-")}`);

let triggerEl = $state(null);
let panelEl = $state(null);
let open = $state(false);
let startDraft = $state("");
let endDraft = $state("");
let validationError = $state("");
let wasOpenOnPointerDown = false;

const supportsInvoker =
  typeof HTMLButtonElement !== "undefined" &&
  "commandForElement" in HTMLButtonElement.prototype;

const hasCustom = $derived(
  Boolean(
    customRange &&
      Number.isFinite(Number(customRange.fromMs)) &&
      Number.isFinite(Number(customRange.toMs)) &&
      Number(customRange.toMs) > Number(customRange.fromMs),
  ),
);

const activePreset = $derived(
  presets.find((p) => p.id === range) ?? presets[0] ?? DEFAULT_PRESETS[1],
);

const triggerLabel = $derived(
  hasCustom
    ? `${formatBucketTime(customRange.fromMs)} – ${formatBucketTime(customRange.toMs)}`
    : activePreset.label,
);

function pad2(n) {
  return String(n).padStart(2, "0");
}

function toLocalInputValue(ms) {
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return "";
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

function parseLocalInputValue(val) {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(
    String(val || "").trim(),
  );
  if (!m) return NaN;
  const dt = new Date(
    Number(m[1]),
    Number(m[2]) - 1,
    Number(m[3]),
    Number(m[4]),
    Number(m[5]),
    Number(m[6] || 0),
    0,
  );
  const ms = dt.getTime();
  return Number.isFinite(ms) ? ms : NaN;
}

function syncDraftFromCurrent() {
  validationError = "";
  if (hasCustom) {
    startDraft = toLocalInputValue(Number(customRange.fromMs));
    endDraft = toLocalInputValue(Number(customRange.toMs));
    return;
  }
  const now = Date.now();
  const span = PRESET_MS[range] ?? PRESET_MS["24h"];
  startDraft = toLocalInputValue(now - span);
  endDraft = toLocalInputValue(now);
}

$effect(() => {
  if (!open || typeof window === "undefined") return;
  return bindAnchoredPosition(triggerEl, panelEl);
});

function closePanel(restoreFocus = false) {
  if (restoreFocus) {
    triggerEl?.focus({ preventScroll: true });
  }
  if (panelEl?.matches?.(":popover-open")) {
    panelEl.hidePopover();
  } else {
    open = false;
  }
}

function handleTriggerPointerDown() {
  wasOpenOnPointerDown = open || Boolean(panelEl?.matches?.(":popover-open"));
}

function handleTriggerKeydown() {
  wasOpenOnPointerDown = false;
}

function handleTriggerClick() {
  const pressedWhileOpen = wasOpenOnPointerDown;
  wasOpenOnPointerDown = false;
  if (!supportsInvoker) {
    if (open || panelEl?.matches?.(":popover-open")) {
      closePanel(false);
    } else if (!pressedWhileOpen) {
      // Avoid reopening right after native pointerup light-dismiss closed the popover
      panelEl?.showPopover?.({ source: triggerEl });
    }
  }
}

function handleToggle(e) {
  const isOpen = e.newState === "open";
  open = isOpen;
  if (isOpen) {
    syncDraftFromCurrent();
    positionAnchoredPopover(triggerEl, panelEl);
  } else {
    validationError = "";
    clearAnchoredPosition(panelEl);
    if (panelEl?.contains(document.activeElement)) {
      triggerEl?.focus({ preventScroll: true });
    }
  }
}

function selectPreset(presetId) {
  range = presetId;
  customRange = null;
  validationError = "";
  onchange?.({ range: presetId, customRange: null });
  closePanel(true);
}

function applyCustomRange(e) {
  e.preventDefault();
  const fromMs = parseLocalInputValue(startDraft);
  const toMs = parseLocalInputValue(endDraft);
  if (!Number.isFinite(fromMs) || !Number.isFinite(toMs)) {
    validationError = "Please enter valid start and end timestamps.";
    return;
  }
  if (fromMs >= toMs) {
    validationError = "Start time must be earlier than end time.";
    return;
  }
  validationError = "";
  const nextCustom = { fromMs, toMs };
  customRange = nextCustom;
  onchange?.({ range, customRange: nextCustom });
  closePanel(true);
}

function resetRange() {
  const nextDefault = presets.some((p) => p.id === defaultRange)
    ? defaultRange
    : presets.some((p) => p.id === "24h")
      ? "24h"
      : (presets[0]?.id ?? defaultRange);
  range = nextDefault;
  customRange = null;
  validationError = "";
  onchange?.({ range: nextDefault, customRange: null });
  closePanel(true);
}
</script>

<Button
  bind:ref={triggerEl}
  variant="secondary"
  size="md"
  aria-expanded={open ? "true" : "false"}
  aria-controls={panelId}
  aria-label="Time range: {triggerLabel}"
  class="h-8 gap-1.5 px-2.5 text-xs tabular-nums {hasCustom ? 'ring-1 ring-inset ring-ring/50' : ''}"
  style="anchor-name: {anchorName};"
  {...({ commandfor: panelId, command: "toggle-popover" })}
  onpointerdown={handleTriggerPointerDown}
  onpointercancel={() => {
    wasOpenOnPointerDown = false;
  }}
  onblur={() => {
    wasOpenOnPointerDown = false;
  }}
  onkeydown={handleTriggerKeydown}
  onclick={handleTriggerClick}
>
  <Icon name="clock" size={14} class="text-muted-foreground" />
  <span class="max-w-44 truncate">{triggerLabel}</span>
  <Icon name="chevron-down" size={13} class="text-muted-foreground" />
</Button>

<!-- Disclosure panel (not role="menu" since it contains form date inputs) -->
<div
  bind:this={panelEl}
  id={panelId}
  popover="auto"
  ontoggle={handleToggle}
  style="position-anchor: {anchorName};"
  class="who-popover-anchored w-[min(21rem,calc(100dvw-1rem))] rounded-xl border border-border bg-popover p-2 text-popover-foreground shadow-overlay"
>
  <div role="group" aria-label="Preset time ranges" class="flex flex-col gap-0.5">
    {#each presets as p (p.id)}
      {@const selected = !hasCustom && range === p.id}
      <button
        type="button"
        aria-pressed={selected}
        onclick={() => selectPreset(p.id)}
        class="flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/60 {selected
          ? 'bg-muted font-medium text-foreground'
          : 'text-muted-foreground hover:bg-muted/65 hover:text-foreground'}"
      >
        <span>{p.label}</span>
        {#if selected}
          <Icon name="check" size={13} class="text-foreground" />
        {:else if p.shortLabel}
          <span class="font-mono text-[11px] text-faint-foreground">{p.shortLabel}</span>
        {/if}
      </button>
    {/each}
  </div>

  <hr class="my-2 border-0 border-t border-border" />

  <form onsubmit={applyCustomRange} class="flex flex-col gap-2 px-1 pb-0.5">
    <div class="flex items-center gap-1.5 text-xs font-medium text-foreground">
      <Icon name="calendar" size={13} class="text-muted-foreground" />
      <span>Custom range</span>
    </div>

    <div class="flex flex-col gap-1">
      <label for={startInputId} class="text-[11px] font-medium text-muted-foreground">
        Start
      </label>
      <input
        id={startInputId}
        type="datetime-local"
        bind:value={startDraft}
        class="h-8 w-full rounded-lg border border-input bg-card px-2.5 font-mono text-xs text-foreground shadow-2xs outline-none focus:border-ring focus:ring-2 focus:ring-ring/40"
      />
    </div>

    <div class="flex flex-col gap-1">
      <label for={endInputId} class="text-[11px] font-medium text-muted-foreground">
        End
      </label>
      <input
        id={endInputId}
        type="datetime-local"
        bind:value={endDraft}
        class="h-8 w-full rounded-lg border border-input bg-card px-2.5 font-mono text-xs text-foreground shadow-2xs outline-none focus:border-ring focus:ring-2 focus:ring-ring/40"
      />
    </div>

    {#if validationError}
      <p role="alert" class="text-xs text-error">
        {validationError}
      </p>
    {/if}

    <div class="flex items-center justify-end gap-1.5 pt-1">
      <Button variant="ghost" size="xs" onclick={resetRange}>
        Reset
      </Button>
      <Button type="submit" variant="primary" size="xs">
        Apply
      </Button>
    </div>
  </form>
</div>
