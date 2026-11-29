<script>
import Icon from "./Icon.svelte";

let {
  icon = "info",
  title = "",
  action = undefined,
  children = undefined,
  class: className = "",
} = $props();
</script>

<div
  class="mx-auto flex max-w-md flex-col items-center justify-center gap-2.5 px-6 py-10 text-center {className}"
>
  {#if icon}
    <span
      class="grid size-10 place-items-center rounded-[10px] bg-sidebar text-muted-foreground ring-1 ring-border"
    >
      <Icon name={icon} size={18} />
    </span>
  {/if}
  {#if title}
    <h2 class="text-sm font-semibold text-foreground">{title}</h2>
  {/if}
  {#if children}
    <p class="max-w-sm text-sm leading-relaxed text-balance text-muted-foreground">
      {@render children()}
    </p>
  {/if}
  {#if action}
    <div class="pt-1.5">
      {@render action()}
    </div>
  {/if}
</div>
