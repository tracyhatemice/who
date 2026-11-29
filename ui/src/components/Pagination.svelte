<script>
import { formatNumber } from "../lib/format.js";
import { buildPageNumbers } from "../lib/pagination.js";
import Icon from "./Icon.svelte";

let {
  total = 0,
  page = 1,
  pageSize = 25,
  pageSizes = [25, 50, 100],
  compact = false,
  onpagechange = undefined,
  onpagesizechange = undefined,
} = $props();

const safeTotal = $derived(Math.max(0, Math.trunc(Number(total) || 0)));
const safePageSize = $derived(Math.max(1, Math.trunc(Number(pageSize) || 25)));
const totalPages = $derived(
  safeTotal > 0 ? Math.ceil(safeTotal / safePageSize) : 0,
);
const currentPage = $derived(
  totalPages > 0
    ? Math.min(Math.max(1, Math.trunc(Number(page) || 1)), totalPages)
    : 1,
);
const start = $derived(
  safeTotal > 0 ? (currentPage - 1) * safePageSize + 1 : 0,
);
const end = $derived(
  safeTotal > 0 ? Math.min(safeTotal, currentPage * safePageSize) : 0,
);
const pages = $derived(buildPageNumbers(currentPage, totalPages));

const sizeOptions = $derived.by(() => {
  const base = Array.isArray(pageSizes) ? pageSizes : [25, 50, 100];
  const merged = new Set(
    [...base, safePageSize]
      .map((n) => Math.trunc(Number(n) || 0))
      .filter((n) => n > 0),
  );
  return [...merged].sort((a, b) => a - b);
});

function goTo(targetPage) {
  if (targetPage < 1 || targetPage > totalPages || targetPage === currentPage) {
    return;
  }
  onpagechange?.(targetPage);
}

function handleSizeChange(e) {
  const nextSize = Math.max(1, Math.trunc(Number(e.currentTarget.value) || 25));
  if (nextSize !== safePageSize) {
    onpagesizechange?.(nextSize);
  }
}
</script>

<div
  class="flex flex-wrap items-center justify-between text-xs text-muted-foreground tabular-nums {compact
    ? 'gap-2 pt-1'
    : 'gap-3 pt-1'}"
>
  <div>
    {#if safeTotal === 0}
      <span>0 results</span>
    {:else}
      <span>
        Showing
        <span class="font-medium text-foreground">{formatNumber(start)}–{formatNumber(end)}</span>
        of
        <span class="font-medium text-foreground">{formatNumber(safeTotal)}</span>
      </span>
    {/if}
  </div>

  {#if safeTotal > 0}
    <div class="flex flex-wrap items-center {compact ? 'gap-2' : 'gap-3'}">
      {#if onpagesizechange}
        <select
          aria-label="Rows per page"
          value={String(safePageSize)}
          onchange={handleSizeChange}
          class="rounded-md border border-input bg-card text-xs text-foreground shadow-2xs outline-none focus:border-ring focus:ring-2 focus:ring-ring/40 {compact
            ? 'h-7 px-1.5'
            : 'h-7.5 px-2'}"
        >
          {#each sizeOptions as size (size)}
            <option value={String(size)}>{size} / page</option>
          {/each}
        </select>
      {/if}

      <nav aria-label="Pagination" class="flex items-center gap-1">
        <button
          type="button"
          aria-label="Previous page"
          disabled={currentPage <= 1}
          onclick={() => goTo(currentPage - 1)}
          class="inline-flex items-center justify-center gap-1 rounded-md border border-border bg-card font-medium text-foreground shadow-2xs outline-none transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-45 {compact
            ? 'h-7 px-1.5'
            : 'h-7.5 px-2'}"
        >
          <Icon name="chevron-left" size={14} />
          {#if !compact}
            <span class="hidden sm:inline">Prev</span>
          {/if}
        </button>

        {#each pages as item, idx (`${idx}:${item}`)}
          {#if item === "…"}
            <span
              aria-hidden="true"
              class="inline-flex items-center justify-center px-1 text-faint-foreground select-none {compact
                ? 'h-7 min-w-5'
                : 'h-7.5 min-w-6'}"
            >
              …
            </span>
          {:else}
            {@const active = item === currentPage}
            <button
              type="button"
              aria-label="Page {item}"
              aria-current={active ? "page" : undefined}
              onclick={() => goTo(item)}
              class="inline-flex items-center justify-center rounded-md font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/60 {compact
                ? 'h-7 min-w-7 px-1.5'
                : 'h-7.5 min-w-7.5 px-2'} {active
                ? 'bg-primary text-primary-foreground shadow-2xs'
                : 'text-muted-foreground hover:bg-muted hover:text-foreground'}"
            >
              {item}
            </button>
          {/if}
        {/each}

        <button
          type="button"
          aria-label="Next page"
          disabled={currentPage >= totalPages}
          onclick={() => goTo(currentPage + 1)}
          class="inline-flex items-center justify-center gap-1 rounded-md border border-border bg-card font-medium text-foreground shadow-2xs outline-none transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-45 {compact
            ? 'h-7 px-1.5'
            : 'h-7.5 px-2'}"
        >
          {#if !compact}
            <span class="hidden sm:inline">Next</span>
          {/if}
          <Icon name="chevron-right" size={14} />
        </button>
      </nav>
    </div>
  {/if}
</div>
