<script>
import { closeTopLayer, isOutsideElementRect } from "../lib/topLayer.js";
import Button from "./Button.svelte";
import Icon from "./Icon.svelte";

let {
  open = $bindable(false),
  title = "",
  description = "",
  lead = undefined,
  actions = undefined,
  onclose = undefined,
  children = undefined,
} = $props();

const uid = $props.id();
const titleId = $derived(`${uid}-drawer-title`);
const descId = $derived(`${uid}-drawer-desc`);

let dialogEl = $state(null);
let pressedOutside = false;

$effect(() => {
  if (!dialogEl) return;
  if (open) {
    dialogEl.removeAttribute("data-closing");
    pressedOutside = false;
    if (!dialogEl.open) {
      dialogEl.showModal();
    }
  } else if (dialogEl.open) {
    closeTopLayer(dialogEl);
  }
});

function handlePointerDown(e) {
  if (!dialogEl) return;
  pressedOutside = e.target === dialogEl && isOutsideElementRect(e, dialogEl);
}

function handlePointerUp(e) {
  if (!dialogEl) return;
  if (pressedOutside && e.target === dialogEl && isOutsideElementRect(e, dialogEl)) {
    closeTopLayer(dialogEl);
  }
  pressedOutside = false;
}

function handleCancel(e) {
  if (e.cancelable) {
    e.preventDefault();
    closeTopLayer(dialogEl);
  }
}

function handleNativeClose() {
  if (dialogEl) {
    dialogEl.returnValue = "";
    dialogEl.removeAttribute("data-closing");
  }
  pressedOutside = false;
  const wasOpen = open;
  open = false;
  if (wasOpen) onclose?.();
}

function requestClose() {
  closeTopLayer(dialogEl);
}
</script>

<dialog
  bind:this={dialogEl}
  aria-labelledby={titleId}
  aria-describedby={description ? descId : undefined}
  onpointerdown={handlePointerDown}
  onpointerup={handlePointerUp}
  onpointercancel={() => {
    pressedOutside = false;
  }}
  oncancel={handleCancel}
  onclose={handleNativeClose}
  class="who-drawer border-0 border-s border-border bg-background p-0 text-foreground shadow-overlay"
>
  <div class="flex h-full min-h-0 flex-col">
    <div class="flex shrink-0 items-center gap-3 border-b border-border px-5 py-3.5">
      {#if lead}
        {@render lead()}
      {/if}
      <div class="min-w-0 flex-1">
        <h1 id={titleId} class="truncate text-[15px] font-semibold text-foreground">
          {title}
        </h1>
        {#if description}
          <p id={descId} class="mt-0.5 truncate text-xs text-muted-foreground">
            {description}
          </p>
        {/if}
      </div>
      {#if actions}
        <div class="flex shrink-0 items-center gap-1.5">
          {@render actions()}
        </div>
      {/if}
      <Button
        variant="ghost"
        size="sm"
        icon
        aria-label="Close drawer"
        onclick={requestClose}
      >
        <Icon name="x" size={16} />
      </Button>
    </div>

    <div class="min-h-0 flex-1 overflow-y-auto px-5 py-4">
      {@render children?.()}
    </div>
  </div>
</dialog>
