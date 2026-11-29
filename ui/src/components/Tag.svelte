<script>
let {
  tone = "neutral",
  dot = false,
  class: className = "",
  children,
} = $props();

const TONES = {
  neutral:
    "bg-secondary text-muted-foreground ring-1 ring-inset ring-border",
  brand:
    "bg-[var(--badge-blue-bg)] text-[var(--badge-blue-fg)] ring-1 ring-inset ring-[color-mix(in_oklch,var(--badge-blue-fg)_22%,transparent)]",
  success:
    "bg-[var(--badge-green-bg)] text-[var(--badge-green-fg)] ring-1 ring-inset ring-[color-mix(in_oklch,var(--badge-green-fg)_22%,transparent)]",
  warning:
    "bg-[var(--badge-amber-bg)] text-[var(--badge-amber-fg)] ring-1 ring-inset ring-[color-mix(in_oklch,var(--badge-amber-fg)_24%,transparent)]",
  danger:
    "bg-[var(--badge-red-bg)] text-[var(--badge-red-fg)] ring-1 ring-inset ring-[color-mix(in_oklch,var(--badge-red-fg)_22%,transparent)]",
  outline:
    "bg-background text-foreground ring-1 ring-inset ring-border",
};
</script>

<span
  class="inline-flex h-5 w-fit shrink-0 items-center gap-1 rounded-[5px] px-1.5 text-[11.5px] font-medium whitespace-nowrap {TONES[tone] ?? TONES.neutral} {className}"
>
  {#if dot}
    <span class="size-1.5 shrink-0 rounded-full bg-current" aria-hidden="true"></span>
  {/if}
  {@render children?.()}
</span>
