<script>
import {
  bindAnchoredPosition,
  clearAnchoredPosition,
  positionAnchoredPopover,
} from "../lib/topLayer.js";
import Button from "./Button.svelte";
import Icon from "./Icon.svelte";

let {
  label = "More actions",
  items = [],
  disabled = false,
} = $props();

const uid = $props.id();
const triggerId = $derived(`${uid}-trigger`);
const menuId = $derived(`${uid}-menu`);
const anchorName = $derived(`--who-anchor-${uid.replace(/[^a-zA-Z0-9_-]/g, "-")}`);

let triggerEl = $state(null);
let menuEl = $state(null);
let focusgroupEl = $state(null);
let open = $state(false);

let enterOnOpen = false;
let enterLastOnOpen = false;
let lastInputWasPointer = false;
let wasOpenOnPointerDown = false;

const supportsFocusGroup =
  typeof HTMLElement !== "undefined" && "focusGroup" in HTMLElement.prototype;
const supportsInvoker =
  typeof HTMLButtonElement !== "undefined" &&
  "commandForElement" in HTMLButtonElement.prototype;

const hasIcons = $derived(items.some((item) => Boolean(item?.icon)));

function getEnabledItems() {
  if (!focusgroupEl) return [];
  return [...focusgroupEl.querySelectorAll("button")].filter(
    (btn) => !btn.disabled && btn.getAttribute("aria-disabled") !== "true",
  );
}

// Fallback ARIA roles when native `focusgroup` is unavailable (Firefox/Safari),
// plus menu keyboard handling and click-propagation isolation from clickable table rows.
$effect(() => {
  items;
  if (!focusgroupEl) return;
  if (!supportsFocusGroup) {
    focusgroupEl.setAttribute("role", "menu");
    focusgroupEl.querySelectorAll("button:not([role])").forEach((btn) => {
      btn.setAttribute("role", "menuitem");
    });
  }
});

$effect(() => {
  if (!focusgroupEl) return;
  focusgroupEl.addEventListener("keydown", handleMenuKeydown);
  return () => focusgroupEl.removeEventListener("keydown", handleMenuKeydown);
});

$effect(() => {
  if (!menuEl) return;
  const stopClick = (e) => e.stopPropagation();
  menuEl.addEventListener("click", stopClick);
  return () => menuEl.removeEventListener("click", stopClick);
});

// Reposition fallback fixed coordinates on resize/scroll and close if focus leaves menu system
$effect(() => {
  if (!open || typeof window === "undefined") return;

  const unbindPos = bindAnchoredPosition(triggerEl, menuEl);
  const handleFocusIn = (e) => {
    if (
      !triggerEl?.contains(e.target) &&
      !menuEl?.contains(e.target)
    ) {
      menuEl?.hidePopover?.();
    }
  };

  document.addEventListener("focusin", handleFocusIn);

  return () => {
    unbindPos();
    document.removeEventListener("focusin", handleFocusIn);
  };
});

function closeMenu(restoreFocus = false) {
  if (restoreFocus) {
    triggerEl?.focus({ preventScroll: true });
  }
  if (menuEl?.matches?.(":popover-open")) {
    menuEl.hidePopover();
  } else {
    open = false;
  }
}

function handleTriggerPointerDown(e) {
  e.stopPropagation();
  lastInputWasPointer = true;
  wasOpenOnPointerDown = open || Boolean(menuEl?.matches?.(":popover-open"));
}

function handleTriggerClick(e) {
  e.stopPropagation();
  const pressedWhileOpen = wasOpenOnPointerDown;
  wasOpenOnPointerDown = false;
  if (!supportsInvoker) {
    if (open || menuEl?.matches?.(":popover-open")) {
      closeMenu(false);
    } else if (!pressedWhileOpen) {
      // Avoid reopening right after native pointerup light-dismiss closed the popover
      enterOnOpen = !lastInputWasPointer;
      enterLastOnOpen = false;
      menuEl?.showPopover?.({ source: triggerEl });
    }
    return;
  }
  if (!open && !lastInputWasPointer && !enterLastOnOpen) {
    enterOnOpen = true;
  }
}

function handleTriggerKeydown(e) {
  lastInputWasPointer = false;
  wasOpenOnPointerDown = false;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    e.stopPropagation();
    const wantLast = e.key === "ArrowUp";
    if (open) {
      const enabled = getEnabledItems();
      (wantLast ? enabled.at(-1) : enabled[0])?.focus({ preventScroll: true });
    } else {
      enterOnOpen = !wantLast;
      enterLastOnOpen = wantLast;
      if (supportsInvoker) {
        triggerEl?.click();
      } else {
        menuEl?.showPopover?.({ source: triggerEl });
      }
    }
  } else if (e.key === "Escape" && open) {
    e.preventDefault();
    e.stopPropagation();
    closeMenu(true);
  }
}

function handleMenuKeydown(e) {
  if (e.key === "Escape") {
    e.preventDefault();
    e.stopPropagation();
    closeMenu(true);
    return;
  }

  if (e.key === "Tab") {
    // Close without trapping Tab so focus advances naturally from the trigger
    triggerEl?.focus({ preventScroll: true });
    menuEl?.hidePopover?.();
    return;
  }

  if (
    !supportsFocusGroup &&
    ["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)
  ) {
    const enabled = getEnabledItems();
    if (enabled.length === 0) return;
    const current = enabled.indexOf(document.activeElement);
    let next;
    if (e.key === "Home") {
      next = 0;
    } else if (e.key === "End") {
      next = enabled.length - 1;
    } else if (current < 0) {
      next = e.key === "ArrowUp" ? enabled.length - 1 : 0;
    } else {
      next =
        (current + (e.key === "ArrowUp" ? -1 : 1) + enabled.length) %
        enabled.length;
    }
    e.preventDefault();
    e.stopPropagation();
    enabled[next]?.focus({ preventScroll: true });
  }
}

function handleToggle(e) {
  const isOpen = e.newState === "open";
  open = isOpen;

  if (isOpen) {
    positionAnchoredPopover(triggerEl, menuEl);
    if (enterLastOnOpen) {
      enterLastOnOpen = false;
      enterOnOpen = false;
      queueMicrotask(() => {
        getEnabledItems().at(-1)?.focus({ preventScroll: true });
      });
    } else if (enterOnOpen) {
      enterOnOpen = false;
      queueMicrotask(() => {
        getEnabledItems()[0]?.focus({ preventScroll: true });
      });
    } else if (lastInputWasPointer) {
      triggerEl?.focus({ preventScroll: true });
    }
    lastInputWasPointer = false;
  } else {
    enterOnOpen = false;
    enterLastOnOpen = false;
    lastInputWasPointer = false;
    clearAnchoredPosition(menuEl);
    if (menuEl?.contains(document.activeElement)) {
      triggerEl?.focus({ preventScroll: true });
    }
  }
}

function handleItemPointerMove(e, item) {
  if (item.disabled) return;
  if (document.activeElement !== e.currentTarget) {
    e.currentTarget.focus({ preventScroll: true });
  }
}

function handleItemClick(e, item) {
  e.stopPropagation();
  if (item.disabled) return;
  closeMenu(true);
  item.onclick?.(e);
}
</script>

<Button
  bind:ref={triggerEl}
  id={triggerId}
  variant="ghost"
  size="xs"
  icon
  disabled={disabled || items.length === 0}
  aria-label={label}
  title={label}
  aria-haspopup="menu"
  aria-expanded={open ? "true" : "false"}
  class={open ? "bg-foreground/8 text-foreground" : ""}
  style="anchor-name: {anchorName};"
  {...({ commandfor: menuId, command: "toggle-popover" })}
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
  <Icon name="more-horizontal" size={14} />
</Button>

<!-- Placed directly after trigger so browsers add no implicit aria-details -->
<div
  bind:this={menuEl}
  id={menuId}
  popover="auto"
  ontoggle={handleToggle}
  style="position-anchor: {anchorName};"
  class="who-popover-anchored min-w-44 rounded-xl border border-border bg-popover p-1 text-popover-foreground shadow-overlay"
>
  <!-- Nested wrapper required so Chromium retains focusgroup keyboard navigation inside popover -->
  <div
    bind:this={focusgroupEl}
    {...({ focusgroup: "menu nomemory" })}
    aria-labelledby={triggerId}
    class="flex flex-col gap-0.5 outline-none"
  >
    {#each items as item, idx (item.id)}
      {#if item.dividerBefore && idx > 0}
        <hr class="my-1 border-0 border-t border-border" />
      {/if}
      <button
        type="button"
        disabled={Boolean(item.disabled)}
        onpointermove={(e) => handleItemPointerMove(e, item)}
        onclick={(e) => handleItemClick(e, item)}
        class="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs font-medium outline-none transition-colors disabled:pointer-events-none disabled:opacity-45 {item.danger
          ? 'text-destructive hover:bg-destructive/10 focus:bg-destructive/10'
          : 'text-foreground hover:bg-muted focus:bg-muted'}"
      >
        {#if hasIcons}
          <span class="grid size-3.5 shrink-0 place-items-center" aria-hidden="true">
            {#if item.icon}
              <Icon name={item.icon} size={13.5} />
            {/if}
          </span>
        {/if}
        <span class="min-w-0 flex-1 truncate">{item.label}</span>
      </button>
    {/each}
  </div>
</div>
