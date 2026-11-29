<script>
import { formatNumber } from "../lib/format.js";
import Empty from "./Empty.svelte";

let {
  sections = [],
  total = 0,
  loading = false,
  onselect = undefined,
} = $props();

const hasAnyItems = $derived(
  sections.some((section) => Array.isArray(section?.items) && section.items.length > 0),
);

function itemPercent(item, sectionItems) {
  if (Number.isFinite(Number(item?.percent))) {
    return Math.min(100, Math.max(0, Number(item.percent)));
  }
  const denom =
    Number(total) > 0
      ? Number(total)
      : sectionItems.reduce((acc, cur) => acc + Number(cur?.count ?? 0), 0);
  if (denom <= 0) return 0;
  return Math.min(100, Math.max(0, (Number(item?.count ?? 0) / denom) * 100));
}

function handleSelect(section, item) {
  const key = item?.filterKey || section?.key;
  const value = item?.filterValue ?? item?.value;
  if (!key || value == null || value === "") return;
  onselect?.({ key, value: String(value) });
}
</script>

{#if loading && !hasAnyItems}
  <div
    class="grid grid-cols-1 gap-4 lg:grid-cols-2"
    aria-busy="true"
    aria-label="Loading ranked breakdowns"
  >
    {#each [1, 2, 3, 4] as idx (idx)}
      <div class="rounded-xl border border-border bg-card p-4 shadow-panel">
        <div class="h-3.5 w-32 rounded bg-muted"></div>
        <div class="mt-3 flex flex-col gap-2">
          {#each [1, 2, 3, 4] as row (row)}
            <div class="h-7 rounded-lg bg-muted/70"></div>
          {/each}
        </div>
      </div>
    {/each}
  </div>
{:else if !hasAnyItems}
  <div class="rounded-xl border border-border bg-card shadow-panel">
    <Empty icon="bar-chart" title="No breakdown data">
      No events matched the selected time window and filters.
    </Empty>
  </div>
{:else}
  <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
    {#each sections as section (section.key)}
      {@const sectionItems = section.items ?? []}
      <section class="flex flex-col rounded-xl border border-border bg-card shadow-panel">
        <header class="flex items-center justify-between gap-2 border-b border-border px-4 py-2.5">
          <h2 class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
            {section.title}
          </h2>
          {#if sectionItems.length > 0}
            <span class="text-[11px] text-faint-foreground tabular-nums">
              Top {sectionItems.length}
            </span>
          {/if}
        </header>

        {#if sectionItems.length === 0}
          <div class="px-4 py-6 text-center text-xs text-faint-foreground">
            No entries recorded for this dimension.
          </div>
        {:else}
          <ul class="flex flex-col gap-1 p-2">
            {#each sectionItems as item (`${section.key}:${item.value}`)}
              {@const pct = itemPercent(item, sectionItems)}
              {@const display = item.label || item.value || "—"}
              <li>
                <button
                  type="button"
                  onclick={() => handleSelect(section, item)}
                  class="relative flex w-full items-center justify-between gap-3 overflow-hidden rounded-lg px-2.5 py-1.5 text-left text-xs outline-none transition-colors hover:bg-muted/55 focus-visible:ring-2 focus-visible:ring-ring/60"
                >
                  <span
                    aria-hidden="true"
                    class="pointer-events-none absolute inset-y-0 left-0 rounded-lg bg-primary/8 transition-[width] duration-300 ease-out dark:bg-primary/14"
                    style="width: {pct}%"
                  ></span>
                  <span
                    class="relative z-10 min-w-0 flex-1 truncate font-mono text-xs text-foreground"
                    title={display}
                  >
                    {display}
                  </span>
                  <span class="relative z-10 flex shrink-0 items-center gap-2.5 font-mono text-[11.5px] tabular-nums">
                    <span class="font-medium text-foreground">
                      {formatNumber(item.count)}
                    </span>
                    <span class="w-12 text-right text-muted-foreground">
                      {pct.toFixed(1)}%
                    </span>
                  </span>
                </button>
              </li>
            {/each}
          </ul>
        {/if}
      </section>
    {/each}
  </div>
{/if}
