<script>
import { tick, untrack } from "svelte";
import {
  addUniqueChip,
  getSuggestions,
  parseFilterInput,
  splitLiveFilterDraft,
} from "../lib/filterQuery.js";
import Icon from "./Icon.svelte";

let {
  schema = [],
  chips = $bindable([]),
  text = $bindable(""),
  facets = {},
  placeholder = "Filter or search…",
  label = "Filter items",
  onchange = undefined,
} = $props();

const uid = $props.id();
const inputId = $derived(`${uid}-input`);
const listboxId = $derived(`${uid}-listbox`);

let inputEl = $state(null);
let draft = $state(untrack(() => String(text ?? "")));
let lastSyncedText = untrack(() => String(text ?? ""));
let lastSyncedChipCount = untrack(() =>
  Array.isArray(chips) ? chips.length : 0,
);
let focused = $state(false);
let dismissed = $state(false);
let activeIndex = $state(-1);

const allowedKeys = $derived(
  (Array.isArray(schema) ? schema : [])
    .map((entry) => entry?.key)
    .filter(Boolean),
);

const suggestions = $derived(getSuggestions(draft, chips, schema, facets));
const dropdownOpen = $derived(
  focused && !dismissed && suggestions.items.length > 0,
);
const activeOptionId = $derived(
  dropdownOpen && activeIndex >= 0 && activeIndex < suggestions.items.length
    ? `${uid}-opt-${activeIndex}`
    : undefined,
);
const hasActiveFilters = $derived(
  (chips?.length ?? 0) > 0 || Boolean(text) || Boolean(draft),
);

// Sync external clears or mutations of `text` or `chips` (e.g. Empty-state "Reset filters")
$effect(() => {
  const nextExternal = String(text ?? "");
  const nextChipCount = Array.isArray(chips) ? chips.length : 0;
  const textChangedExternally = nextExternal !== lastSyncedText;
  const chipsClearedExternally =
    lastSyncedChipCount > 0 && nextChipCount === 0 && nextExternal === "";

  lastSyncedChipCount = nextChipCount;

  if (textChangedExternally || chipsClearedExternally) {
    lastSyncedText = nextExternal;
    draft = nextExternal;
    activeIndex = -1;
    dismissed = true;
  }
});

// Keep activeIndex bounded whenever suggestions shrink
$effect(() => {
  const len = suggestions.items.length;
  if (activeIndex >= len) {
    activeIndex = len > 0 ? len - 1 : -1;
  }
});

function chipsSignature(list) {
  return (list ?? []).map((c) => `${c?.key ?? ""}\0${c?.value ?? ""}`).join("\n");
}

function emitUpdate(nextChips, nextText) {
  const cleanText = String(nextText ?? "");
  const chipsChanged = chipsSignature(nextChips) !== chipsSignature(chips);
  const textChanged = cleanText !== String(text ?? "");
  if (chipsChanged) {
    lastSyncedChipCount = Array.isArray(nextChips) ? nextChips.length : 0;
    chips = nextChips;
  }
  if (textChanged) {
    lastSyncedText = cleanText;
    text = cleanText;
  }
  if (chipsChanged || textChanged) {
    onchange?.({ chips: nextChips, text: cleanText });
  }
}

function appendTokens(baseChips, tokens) {
  let next = Array.isArray(baseChips) ? baseChips : [];
  for (const tok of tokens) {
    next = addUniqueChip(next, tok.key, tok.value);
  }
  return next;
}

function scrollActiveOptionIntoView() {
  tick().then(() => {
    if (!activeOptionId || typeof document === "undefined") return;
    document.getElementById(activeOptionId)?.scrollIntoView?.({
      block: "nearest",
    });
  });
}

function handleInput() {
  dismissed = false;
  activeIndex = -1;

  const live = splitLiveFilterDraft(draft, allowedKeys);
  if (live.committedTokens.length > 0) {
    const nextChips = appendTokens(chips, live.committedTokens);
    const keepTrailingSpace =
      live.trailingRaw === "" && live.prefixText !== "" && /\s$/.test(draft);
    const nextDraft = [live.prefixText, live.trailingRaw]
      .filter(Boolean)
      .join(" ");
    draft = keepTrailingSpace ? `${nextDraft} ` : nextDraft;
    emitUpdate(nextChips, live.text);
    return;
  }

  emitUpdate(chips, live.text);
}

function commitDraft(onlyIfTokens = false) {
  const parsed = parseFilterInput(draft, allowedKeys);
  if (onlyIfTokens && parsed.tokens.length === 0) {
    return;
  }

  const nextChips = appendTokens(chips, parsed.tokens);
  if (parsed.tokens.length > 0 || !onlyIfTokens) {
    draft = parsed.text;
  }
  activeIndex = -1;
  dismissed = true;
  emitUpdate(nextChips, parsed.text);
}

function selectSuggestion(item) {
  if (!item) return;
  const live = splitLiveFilterDraft(draft, allowedKeys);
  let nextChips = appendTokens(chips, live.committedTokens);

  if (suggestions.mode === "key") {
    const tokenPrefix = `${item.key}:`;
    draft = live.prefixText ? `${live.prefixText} ${tokenPrefix}` : tokenPrefix;
    dismissed = false;
    activeIndex = -1;
    emitUpdate(nextChips, live.prefixText);
    inputEl?.focus();
    return;
  }

  nextChips = addUniqueChip(nextChips, suggestions.key, item.value);
  draft = live.prefixText;
  dismissed = true;
  activeIndex = -1;
  emitUpdate(nextChips, live.prefixText);
  inputEl?.focus();
}

function removeChip(chipToRemove) {
  const targetId = chipToRemove?.id ?? `${chipToRemove?.key}:${chipToRemove?.value}`;
  const nextChips = (chips ?? []).filter(
    (c) => (c?.id ?? `${c?.key}:${c?.value}`) !== targetId,
  );
  emitUpdate(nextChips, text);
  inputEl?.focus();
}

function clearAll() {
  draft = "";
  activeIndex = -1;
  dismissed = false;
  emitUpdate([], "");
  inputEl?.focus();
}

function handleKeydown(e) {
  if (e.isComposing || e.keyCode === 229) return;

  const items = suggestions.items;

  if (e.key === "ArrowDown") {
    if (items.length === 0) return;
    e.preventDefault();
    if (!dropdownOpen) {
      dismissed = false;
      activeIndex = 0;
    } else {
      activeIndex = (activeIndex + 1) % items.length;
    }
    scrollActiveOptionIntoView();
    return;
  }

  if (e.key === "ArrowUp") {
    if (items.length === 0) return;
    e.preventDefault();
    if (!dropdownOpen) {
      dismissed = false;
      activeIndex = items.length - 1;
    } else {
      activeIndex = activeIndex <= 0 ? items.length - 1 : activeIndex - 1;
    }
    scrollActiveOptionIntoView();
    return;
  }

  if (e.key === "Enter") {
    e.preventDefault();
    if (dropdownOpen && activeIndex >= 0 && items[activeIndex]) {
      selectSuggestion(items[activeIndex]);
    } else {
      commitDraft(false);
    }
    return;
  }

  if (e.key === "Tab") {
    if (dropdownOpen && activeIndex >= 0 && items[activeIndex]) {
      e.preventDefault();
      selectSuggestion(items[activeIndex]);
    }
    return;
  }

  if (e.key === "Backspace") {
    if (draft === "" && (chips?.length ?? 0) > 0) {
      e.preventDefault();
      emitUpdate(chips.slice(0, -1), text);
    }
    return;
  }

  if (e.key === "Escape" && dropdownOpen) {
    e.preventDefault();
    e.stopPropagation();
    dismissed = true;
    activeIndex = -1;
  }
}

function handleContainerPointerDown(e) {
  if (e.target === inputEl || e.target?.closest?.("button, input")) return;
  e.preventDefault();
  inputEl?.focus();
}
</script>

<div class="relative w-full">
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    onpointerdown={handleContainerPointerDown}
    class="flex min-h-9 w-full flex-wrap items-center gap-1.5 rounded-lg border border-input bg-card px-2.5 py-1 text-sm text-foreground shadow-2xs transition-[border-color,box-shadow] focus-within:border-ring focus-within:ring-2 focus-within:ring-ring/40"
  >
    <Icon name="search" size={14} class="shrink-0 text-faint-foreground" />

    {#each chips as chip (chip.id ?? `${chip.key}:${chip.value}`)}
      <span
        class="inline-flex max-w-full items-center gap-1 rounded-md border border-border bg-sidebar py-0.5 ps-2 pe-1 text-xs text-foreground"
      >
        <span class="shrink-0 text-muted-foreground">{chip.key}:</span>
        <span class="min-w-0 truncate font-mono text-[11.5px]">{chip.value}</span>
        <button
          type="button"
          aria-label="Remove {chip.key}:{chip.value} filter"
          onpointerdown={(e) => e.preventDefault()}
          onclick={() => removeChip(chip)}
          class="inline-flex size-4 shrink-0 items-center justify-center rounded text-faint-foreground transition-colors outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
        >
          <Icon name="x" size={11} />
        </button>
      </span>
    {/each}

    <label class="sr-only" for={inputId}>{label}</label>
    <input
      bind:this={inputEl}
      id={inputId}
      data-search-input
      type="text"
      role="combobox"
      aria-autocomplete="list"
      aria-expanded={dropdownOpen ? "true" : "false"}
      aria-controls={listboxId}
      aria-activedescendant={activeOptionId}
      autocomplete="off"
      autocorrect="off"
      autocapitalize="none"
      spellcheck="false"
      placeholder={(chips?.length ?? 0) === 0 ? placeholder : "Add filter…"}
      bind:value={draft}
      oninput={handleInput}
      onkeydown={handleKeydown}
      onfocus={() => {
        focused = true;
        dismissed = false;
      }}
      onblur={() => {
        focused = false;
        activeIndex = -1;
        commitDraft(true);
        dismissed = false;
      }}
      class="min-w-[8rem] flex-1 bg-transparent py-0.5 text-sm text-foreground outline-none placeholder:text-faint-foreground"
    />

    {#if hasActiveFilters}
      <button
        type="button"
        aria-label="Clear all filters"
        onpointerdown={(e) => e.preventDefault()}
        onclick={clearAll}
        class="inline-flex size-5 shrink-0 items-center justify-center rounded text-faint-foreground transition-colors outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <Icon name="x" size={13} />
      </button>
    {:else}
      <kbd
        aria-hidden="true"
        class="pointer-events-none shrink-0 rounded border border-border bg-sidebar px-1.5 py-0.5 font-sans text-[10.5px] font-medium text-faint-foreground"
      >
        /
      </kbd>
    {/if}
  </div>

  <div
    hidden={!dropdownOpen}
    class="absolute top-full right-0 left-0 z-40 mt-1.5 overflow-hidden rounded-xl border border-border bg-popover p-1 text-popover-foreground shadow-overlay {dropdownOpen
      ? ''
      : 'hidden'}"
  >
    {#if dropdownOpen}
      <div class="px-2.5 py-1 text-[10.5px] font-medium tracking-wide text-faint-foreground uppercase">
        {suggestions.mode === "value" ? `Filter by ${suggestions.key}` : "Filter keys"}
      </div>
    {/if}
    <ul
      id={listboxId}
      role="listbox"
      aria-label={suggestions.mode === "value" ? `${suggestions.key} suggestions` : "Filter keys"}
      class="max-h-60 overflow-y-auto"
    >
      {#if dropdownOpen}
        {#each suggestions.items as item, idx (`${suggestions.mode}:${item.key ?? ""}:${item.value}`)}
          {@const selected = idx === activeIndex}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <li
            id={`${uid}-opt-${idx}`}
            role="option"
            aria-selected={selected ? "true" : "false"}
            onpointerdown={(e) => e.preventDefault()}
            onpointermove={() => {
              if (activeIndex !== idx) activeIndex = idx;
            }}
            onclick={() => selectSuggestion(item)}
            class="flex cursor-pointer items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-xs transition-colors select-none {selected
              ? 'bg-muted text-foreground'
              : 'text-foreground hover:bg-muted/65'}"
          >
            {#if suggestions.mode === "key"}
              <span class="font-mono font-medium text-foreground">{item.key}:</span>
              {#if item.description}
                <span class="min-w-0 truncate text-right text-[11.5px] text-muted-foreground">
                  {item.description}
                </span>
              {/if}
            {:else}
              <span class="min-w-0 truncate font-mono text-foreground">{item.label}</span>
              {#if item.description}
                <span class="shrink-0 text-[11.5px] text-muted-foreground">
                  {item.description}
                </span>
              {:else if item.label !== item.value}
                <span class="shrink-0 font-mono text-[11px] text-faint-foreground">
                  {item.value}
                </span>
              {/if}
            {/if}
          </li>
        {/each}
      {/if}
    </ul>
  </div>
</div>
