<script>
import { closeTopLayer, isOutsideElementRect } from "../lib/topLayer.js";
import Button from "./Button.svelte";
import Icon from "./Icon.svelte";

let {
  open = $bindable(false),
  title = "",
  description = "",
  size = "sm",
  guard = false,
  onclose = undefined,
  children = undefined,
  footer = undefined,
} = $props();

const uid = $props.id();
const titleId = $derived(`${uid}-title`);
const descId = $derived(`${uid}-desc`);

let dialogEl = $state(null);
let pressedOutside = false;

const WIDTHS = {
  sm: "max-w-md",
  md: "max-w-xl",
  lg: "max-w-2xl",
};

const supportsClosedBy =
  typeof HTMLDialogElement !== "undefined" &&
  "closedBy" in HTMLDialogElement.prototype;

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
  if (supportsClosedBy || guard || !dialogEl) return;
  pressedOutside = e.target === dialogEl && isOutsideElementRect(e, dialogEl);
}

function handlePointerUp(e) {
  if (supportsClosedBy || guard || !dialogEl) return;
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

function handleClose() {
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
  {...({ closedby: guard ? "closerequest" : "any" })}
  onpointerdown={handlePointerDown}
  onpointerup={handlePointerUp}
  onpointercancel={() => {
    pressedOutside = false;
  }}
  oncancel={handleCancel}
  onclose={handleClose}
  class="who-dialog m-auto w-[calc(100dvw-2rem)] {WIDTHS[size] ?? WIDTHS.sm} max-h-[calc(100dvh-2rem)] rounded-xl border border-border bg-popover p-0 text-popover-foreground shadow-overlay"
>
  <div class="flex max-h-[calc(100dvh-2rem)] flex-col">
    <div class="flex items-start justify-between gap-3 border-b border-border px-5 py-4">
      <div class="min-w-0 flex-1">
        <h1 id={titleId} class="text-[15px] font-semibold text-balance text-foreground">
          {title}
        </h1>
        {#if description}
          <p id={descId} class="mt-1 text-sm text-pretty text-muted-foreground">
            {description}
          </p>
        {/if}
      </div>
      <Button
        variant="ghost"
        size="sm"
        icon
        aria-label="Close dialog"
        onclick={requestClose}
      >
        <Icon name="x" size={16} />
      </Button>
    </div>

    {#if children}
      <div class="min-h-0 flex-1 overflow-y-auto px-5 py-4">
        {@render children()}
      </div>
    {/if}

    {#if footer}
      <div class="flex flex-wrap items-center justify-end gap-2 border-t border-border bg-sidebar/50 px-5 py-3">
        {@render footer()}
      </div>
    {/if}
  </div>
</dialog>
