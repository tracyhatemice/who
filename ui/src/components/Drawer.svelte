<script>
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
let sheetEl = $state(null);
let closing = $state(false);
let pressedOutside = false;

$effect(() => {
  if (!dialogEl) return;
  if (open) {
    closing = false;
    pressedOutside = false;
    if (!dialogEl.open) {
      dialogEl.showModal();
    }
  } else if (dialogEl.open && !closing) {
    dialogEl.close();
  }
});

function animateAndClose() {
  if (!dialogEl || !dialogEl.open || closing) return;
  const reduceMotion =
    typeof window !== "undefined" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (reduceMotion || !sheetEl) {
    dialogEl.close();
    return;
  }
  closing = true;
  const anim = sheetEl.animate(
    [
      { transform: "translateX(0)", opacity: 1 },
      { transform: "translateX(100%)", opacity: 0.92 },
    ],
    { duration: 180, easing: "cubic-bezier(0.4, 0, 1, 1)", fill: "forwards" },
  );
  anim.finished
    .catch(() => {})
    .finally(() => {
      anim.cancel();
      closing = false;
      if (dialogEl?.open) dialogEl.close();
    });
}

function isOutsideSheet(target) {
  return Boolean(sheetEl && target instanceof Node && !sheetEl.contains(target));
}

function handlePointerDown(e) {
  pressedOutside = isOutsideSheet(e.target);
}

function handlePointerUp(e) {
  pressedOutside = pressedOutside && isOutsideSheet(e.target);
}

function handleBackdropClick(e) {
  if (pressedOutside && isOutsideSheet(e.target)) {
    animateAndClose();
  }
  pressedOutside = false;
}

function handleCancel(e) {
  if (e.cancelable) {
    e.preventDefault();
    animateAndClose();
  }
}

function handleNativeClose() {
  if (dialogEl) dialogEl.returnValue = "";
  closing = false;
  pressedOutside = false;
  const wasOpen = open;
  open = false;
  if (wasOpen) onclose?.();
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
  onclick={handleBackdropClick}
  oncancel={handleCancel}
  onclose={handleNativeClose}
  class="who-drawer fixed inset-0 m-0 h-svh max-h-none w-dvw max-w-none border-0 bg-transparent p-0 text-foreground backdrop:bg-black/45 backdrop:backdrop-blur-[2px] dark:backdrop:bg-black/65"
>
  <div class="flex h-svh w-full justify-end">
    <div
      bind:this={sheetEl}
      class="who-drawer-sheet flex h-svh w-[min(38rem,100dvw)] flex-col border-s border-border bg-background shadow-overlay"
    >
      <div class="flex items-center gap-3 border-b border-border px-5 py-3.5">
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
          onclick={animateAndClose}
        >
          <Icon name="x" size={16} />
        </Button>
      </div>

      <div class="min-h-0 flex-1 overflow-y-auto px-5 py-4">
        {@render children?.()}
      </div>
    </div>
  </div>
</dialog>

<style>
  .who-drawer:not([open]) {
    display: none;
  }

  @media (prefers-reduced-motion: no-preference) {
    .who-drawer[open] .who-drawer-sheet {
      animation: drawer-slide-in 210ms cubic-bezier(0.23, 1, 0.32, 1) both;
    }
  }

  @keyframes drawer-slide-in {
    from {
      transform: translateX(100%);
    }
  }
</style>
