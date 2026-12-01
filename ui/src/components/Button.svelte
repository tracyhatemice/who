<script>
import Icon from "./Icon.svelte";

let {
  variant = "secondary",
  size = "md",
  icon = false,
  leadingIcon = undefined,
  iconSize = 14,
  spinLeading = false,
  href = undefined,
  type = "button",
  loading = false,
  disabled = false,
  class: className = "",
  ref = $bindable(null),
  children,
  ...rest
} = $props();

const BASE =
  "group/button relative isolate inline-flex shrink-0 items-center justify-center rounded-lg bg-clip-padding font-medium whitespace-nowrap select-none outline-none transition-[color,background-color,border-color,box-shadow,scale] duration-150 ease-out motion-reduce:transition-none before:pointer-events-none before:absolute before:inset-0 before:-z-10 before:rounded-[inherit] before:border before:border-transparent focus-visible:ring-2 focus-visible:ring-ring/60 motion-safe:active:scale-[0.98] disabled:pointer-events-none disabled:opacity-50 aria-disabled:pointer-events-none aria-disabled:opacity-50";

const VARIANTS = {
  primary: "t-raise t-raise-primary text-primary-foreground",
  secondary: "t-raise t-raise-outline text-foreground",
  ghost:
    "text-muted-foreground hover:text-foreground hover:before:bg-foreground/6 active:before:bg-foreground/10",
  danger: "t-raise t-raise-destructive text-destructive-foreground",
  "danger-ghost":
    "text-destructive hover:before:bg-destructive/10 active:before:bg-destructive/15",
  link: "text-primary underline-offset-4 hover:underline px-0",
};

const SIZES = {
  xs: ["h-6 gap-1 rounded-md px-2 text-xs", "size-6 rounded-md"],
  sm: ["h-7 gap-1.5 rounded-[7px] px-2.5 text-xs", "size-7 rounded-[7px]"],
  md: ["h-8 gap-1.5 px-3 text-sm", "size-8"],
  lg: ["h-9 gap-2 px-4 text-sm", "size-9"],
};

const classes = $derived(
  `${BASE} ${VARIANTS[variant] ?? VARIANTS.secondary} ${(SIZES[size] ?? SIZES.md)[icon ? 1 : 0]} ${className}`,
);
</script>

{#snippet leadingSlot()}
  {#if leadingIcon}
    {#if loading && !spinLeading}
      <Icon name="loader" size={iconSize} />
    {:else}
      <Icon name={leadingIcon} size={iconSize} class={loading ? "spin" : ""} />
    {/if}
  {:else if loading}
    <Icon name="loader" size={iconSize} />
  {/if}
{/snippet}

{#if href}
  <a
    bind:this={ref}
    {href}
    aria-disabled={disabled || loading || undefined}
    class={classes}
    {...rest}
  >
    {@render leadingSlot()}
    {@render children?.()}
  </a>
{:else}
  <button
    bind:this={ref}
    {type}
    disabled={disabled || loading}
    aria-busy={loading || undefined}
    class={classes}
    {...rest}
  >
    {@render leadingSlot()}
    {@render children?.()}
  </button>
{/if}
