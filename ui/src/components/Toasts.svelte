<script>
import {
  answerConfirm,
  confirmState,
  dismissToast,
  toasts,
} from "../lib/toast.svelte.js";
import Button from "./Button.svelte";
import Dialog from "./Dialog.svelte";
import Icon from "./Icon.svelte";

let cancelBtn = $state(null);

// Put initial focus on the safe Cancel action during destructive confirmations
// per modern-web-guidance `dialog`.
$effect(() => {
  if (confirmState.current?.danger && cancelBtn) {
    queueMicrotask(() => cancelBtn?.focus());
  }
});
</script>

<div
  aria-live="polite"
  aria-atomic="false"
  class="pointer-events-none fixed right-4 bottom-4 z-[95] flex w-[min(23rem,calc(100dvw-2rem))] flex-col gap-2"
>
  {#each toasts as item (item.id)}
    <div
      role={item.tone === "error" ? "alert" : "status"}
      class="toast-card pointer-events-auto flex items-start gap-2.5 rounded-xl border border-border bg-popover px-3.5 py-2.5 text-popover-foreground shadow-overlay"
    >
      <span
        class="mt-0.5 shrink-0 {item.tone === 'error'
          ? 'text-error'
          : item.tone === 'success'
            ? 'text-success'
            : 'text-info'}"
      >
        <Icon
          name={item.tone === "error"
            ? "alert"
            : item.tone === "success"
              ? "check"
              : "info"}
          size={15}
        />
      </span>
      <div class="min-w-0 flex-1">
        <div class="text-xs font-medium text-foreground">{item.title}</div>
        {#if item.detail}
          <div class="mt-0.5 text-xs text-pretty text-muted-foreground">
            {item.detail}
          </div>
        {/if}
      </div>
      <button
        type="button"
        aria-label="Dismiss notification"
        onclick={() => dismissToast(item.id)}
        class="rounded p-0.5 text-faint-foreground hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <Icon name="x" size={13} />
      </button>
    </div>
  {/each}
</div>

{#if confirmState.current}
  {@const c = confirmState.current}
  {#key c.id}
    <Dialog
      open={true}
      title={c.title}
      description={c.description}
      onclose={() => answerConfirm(false)}
    >
      {#snippet footer()}
        <Button bind:ref={cancelBtn} onclick={() => answerConfirm(false)}>
          {c.cancelText}
        </Button>
        <Button
          variant={c.danger ? "danger" : "primary"}
          onclick={() => answerConfirm(true)}
        >
          {c.confirmText}
        </Button>
      {/snippet}
    </Dialog>
  {/key}
{/if}

<style>
  @media (prefers-reduced-motion: no-preference) {
    .toast-card {
      animation: toast-in 180ms cubic-bezier(0.23, 1, 0.32, 1) both;
    }
  }

  @keyframes toast-in {
    from {
      opacity: 0;
      transform: translateY(8px);
    }
  }
</style>
