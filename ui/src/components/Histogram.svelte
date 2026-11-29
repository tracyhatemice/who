<script>
import Button from "./Button.svelte";
import Icon from "./Icon.svelte";
import { formatBucketTime, formatNumber } from "../lib/format.js";

const DAY_MS = 86_400_000;

const SERIES = [
  { id: "iam", label: "/iam", color: "var(--chart-1)" },
  { id: "whois", label: "/whois", color: "var(--chart-2)" },
  { id: "whoami", label: "/whoami", color: "var(--chart-3)" },
];

let {
  buckets = [],
  range = "24h",
  slice = null,
  activeKind = null,
  height = 148,
  onpick = undefined,
  onclear = undefined,
} = $props();

let groupEl = $state(null);
let chartWidth = $state(0);
let hoverIdx = $state(null);
let cursorIdx = $state(null);
let drag = $state(null);
let swallowClick = false;

const bucketWidthMs = $derived.by(() => {
  if (buckets.length >= 2) {
    const diff = buckets[1].bucketStartMs - buckets[0].bucketStartMs;
    if (diff > 0) return diff;
  }
  if (range === "1h") return 150_000;
  if (range === "7d") return 25_200_000;
  if (range === "30d") return 108_000_000;
  return 3_600_000;
});

const rows = $derived(
  buckets.map((b) => {
    const iam = Number(b.iam ?? 0);
    const whois = Number(b.whois ?? 0);
    const whoami = Number(b.whoami ?? 0);
    return {
      startMs: Number(b.bucketStartMs ?? 0),
      iam,
      whois,
      whoami,
      parts: [iam, whois, whoami],
      total: iam + whois + whoami,
    };
  }),
);

const totals = $derived.by(() => {
  let iam = 0;
  let whois = 0;
  let whoami = 0;
  for (const r of rows) {
    iam += r.iam;
    whois += r.whois;
    whoami += r.whoami;
  }
  return { iam, whois, whoami, all: iam + whois + whoami };
});

const maxTotal = $derived(Math.max(1, ...rows.map((r) => r.total)));

const yStep = $derived.by(() => {
  const raw = maxTotal / 3;
  const mag = 10 ** Math.floor(Math.log10(Math.max(1e-9, raw)));
  const nice = [1, 1.5, 2, 2.5, 3, 4, 5, 10]
    .map((m) => m * mag)
    .find((v) => v >= raw);
  return Math.max(1, Math.ceil(nice ?? raw));
});

const yPeak = $derived(yStep * 3);

const barGap = $derived(
  rows.length > 48 ? 2 : rows.length > 24 ? 3 : 4,
);

const dragSpan = $derived(
  drag && drag.a !== drag.b
    ? [Math.min(drag.a, drag.b), Math.max(drag.a, drag.b)]
    : null,
);

const homeIdx = $derived.by(() => {
  if (cursorIdx != null && cursorIdx >= 0 && cursorIdx < rows.length) {
    return cursorIdx;
  }
  const lastNonEmpty = rows.findLastIndex((r) => r.total > 0);
  return lastNonEmpty >= 0 ? lastNonEmpty : 0;
});

function slotAtClientX(clientX) {
  if (!groupEl || rows.length === 0) return 0;
  const rect = groupEl.getBoundingClientRect();
  const ratio = (clientX - rect.left) / Math.max(1, rect.width);
  return Math.min(rows.length - 1, Math.max(0, Math.floor(ratio * rows.length)));
}

function handlePointerDown(e) {
  if (e.button !== 0 || rows.length === 0 || !onpick) return;
  const idx = slotAtClientX(e.clientX);
  drag = { a: idx, b: idx };
  groupEl?.setPointerCapture?.(e.pointerId);
}

function handlePointerMove(e) {
  if (!drag) return;
  const idx = slotAtClientX(e.clientX);
  hoverIdx = idx;
  if (idx !== drag.b) {
    drag = { a: drag.a, b: idx };
  }
}

function handlePointerUp() {
  if (!drag) return;
  const lo = Math.min(drag.a, drag.b);
  const hi = Math.max(drag.a, drag.b);
  const wasRange = lo !== hi;
  drag = null;

  if (wasRange && rows[lo] && rows[hi]) {
    swallowClick = true;
    setTimeout(() => {
      swallowClick = false;
    }, 0);
    onpick?.(rows[lo].startMs, rows[hi].startMs + bucketWidthMs);
  }
}

function handleGroupKeydown(e) {
  if (rows.length === 0) return;
  if (e.key === "Escape" && slice && onclear) {
    e.preventDefault();
    onclear();
    return;
  }
  const moves = { ArrowLeft: -1, ArrowRight: 1, Home: -Infinity, End: Infinity };
  const delta = moves[e.key];
  if (!delta) return;
  e.preventDefault();

  const cur = homeIdx;
  const next =
    delta === -Infinity
      ? 0
      : delta === Infinity
        ? rows.length - 1
        : Math.min(rows.length - 1, Math.max(0, cur + delta));

  cursorIdx = next;
  hoverIdx = next;
  groupEl?.querySelectorAll("button")[next]?.focus();
}

function attachBrush(node) {
  const handlers = {
    pointerleave: () => {
      if (!drag) hoverIdx = null;
    },
    pointerdown: handlePointerDown,
    pointermove: handlePointerMove,
    pointerup: handlePointerUp,
    pointercancel: () => {
      drag = null;
    },
    keydown: handleGroupKeydown,
  };
  for (const [ev, fn] of Object.entries(handlers)) {
    node.addEventListener(ev, fn);
  }
  return () => {
    for (const [ev, fn] of Object.entries(handlers)) {
      node.removeEventListener(ev, fn);
    }
  };
}

const hourFmt = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});

const dayFmt = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
});

function formatWindow(startMs, endMs = startMs + bucketWidthMs) {
  if (!startMs) return "";
  if (bucketWidthMs >= DAY_MS) {
    return endMs - startMs > bucketWidthMs
      ? `${dayFmt.format(new Date(startMs))} – ${dayFmt.format(new Date(endMs))}`
      : dayFmt.format(new Date(startMs));
  }
  return `${formatBucketTime(startMs)} – ${hourFmt.format(new Date(endMs))}`;
}

const xTicks = $derived.by(() => {
  if (rows.length === 0) return [];
  const count = chartWidth && chartWidth < 460 ? 3 : 5;
  const out = [];
  const stepIdx = Math.max(1, Math.floor((rows.length - 1) / count));
  for (let i = 0; i < rows.length; i += stepIdx) {
    const at = rows.length > 1 ? i / rows.length : 0;
    if (at > 0.88) break;
    const d = new Date(rows[i].startMs);
    out.push({
      key: rows[i].startMs,
      at,
      label: bucketWidthMs >= DAY_MS ? dayFmt.format(d) : hourFmt.format(d),
    });
  }
  return out;
});

const tooltip = $derived.by(() => {
  if (!chartWidth || rows.length === 0) return null;
  const slotW = chartWidth / rows.length;

  if (dragSpan) {
    const [lo, hi] = dragSpan;
    const sub = rows.slice(lo, hi + 1);
    const parts = SERIES.map((_, j) => sub.reduce((sum, r) => sum + r.parts[j], 0));
    const rightEdge = 36 + (hi + 1) * slotW + 8;
    const x =
      rightEdge + 208 <= 36 + chartWidth
        ? rightEdge
        : Math.max(0, 36 + lo * slotW - 216);
    return {
      label: formatWindow(rows[lo].startMs, rows[hi].startMs + bucketWidthMs),
      parts,
      total: parts.reduce((a, b) => a + b, 0),
      x,
    };
  }

  if (hoverIdx == null || !rows[hoverIdx]) return null;
  const r = rows[hoverIdx];
  const mid = 36 + (hoverIdx + 0.5) * slotW;
  const fitsRight = mid + slotW / 2 + 8 + 208 <= 36 + chartWidth;
  return {
    label: formatWindow(r.startMs),
    parts: r.parts,
    total: r.total,
    x: Math.max(0, fitsRight ? mid + slotW / 2 + 8 : mid - slotW / 2 - 216),
  };
});
</script>

<figure class="rounded-xl border border-border bg-card p-4 shadow-panel">
  <figcaption class="flex flex-wrap items-center justify-between gap-2 pb-3">
    <div class="flex flex-wrap items-center gap-2">
      <h2 class="text-sm font-semibold text-foreground">
        Request Volume
      </h2>
      <span class="text-xs text-muted-foreground tabular-nums">
        ({formatNumber(totals.all)} {totals.all === 1 ? "request" : "requests"})
      </span>

      {#if slice}
        <span class="inline-flex items-center gap-1 rounded-md border border-border bg-sidebar px-2 py-0.5 font-mono text-[11px] tabular-nums text-foreground">
          {formatBucketTime(slice.fromMs)} – {formatBucketTime(slice.toMs)}
        </span>
        {#if onclear}
          <Button variant="ghost" size="xs" onclick={onclear}>
            <Icon name="x" size={12} />
            Reset zoom
          </Button>
        {/if}
      {/if}
    </div>

    <div class="flex flex-wrap items-center gap-3 text-xs text-muted-foreground tabular-nums">
      {#each SERIES as s (s.id)}
        <span class="inline-flex items-center gap-1.5">
          <span class="size-2 rounded-xs" style:background={s.color}></span>
          <span class="font-mono">{s.label}</span>
          <span class="text-foreground">({formatNumber(totals[s.id])})</span>
        </span>
      {/each}
    </div>
  </figcaption>

  {#if rows.length === 0}
    <div
      class="flex items-center justify-center rounded-lg border border-dashed border-border text-xs text-muted-foreground"
      style:height="{height}px"
    >
      No traffic buckets in the selected time window.
    </div>
  {:else}
    <div class="relative pl-9">
      <!-- Y-Axis Gridlines -->
      <div
        class="pointer-events-none absolute inset-x-0 top-0"
        style:height="{height}px"
        aria-hidden="true"
      >
        {#each [3, 2, 1, 0] as stepIdx (stepIdx)}
          <div
            class="absolute inset-x-0 flex -translate-y-1/2 items-center"
            style:top="{((3 - stepIdx) / 3) * 100}%"
          >
            <span class="w-9 pr-2 text-right text-[11px] text-faint-foreground tabular-nums">
              {formatNumber(yStep * stepIdx)}
            </span>
            <span
              class="flex-1 border-t {stepIdx > 0
                ? 'border-dashed border-border/80'
                : 'border-border'}"
            ></span>
          </div>
        {/each}
      </div>

      <!-- Interactive Stacked Bars -->
      <div
        bind:this={groupEl}
        bind:clientWidth={chartWidth}
        role="group"
        aria-label="HTTP requests over time. Activate a bar or drag across bars to filter to that time window."
        {@attach attachBrush}
        class="relative flex touch-pan-y items-end select-none"
        style:height="{height}px"
        style:gap="{barGap}px"
      >
        {#if dragSpan}
          <span
            aria-hidden="true"
            class="pointer-events-none absolute inset-y-0 rounded-xs bg-foreground/8 ring-1 ring-inset ring-ring/40"
            style:left="{(dragSpan[0] / rows.length) * 100}%"
            style:width="{((dragSpan[1] - dragSpan[0] + 1) / rows.length) * 100}%"
          ></span>
        {/if}

        {#each rows as r, i (r.startMs || i)}
          {@const inDrag = dragSpan ? i >= dragSpan[0] && i <= dragSpan[1] : false}
          {@const dimmed =
            dragSpan
              ? !inDrag
              : hoverIdx != null && hoverIdx !== i}
          <button
            type="button"
            tabindex={i === homeIdx ? 0 : -1}
            aria-pressed={inDrag}
            aria-label="{formatWindow(r.startMs)}: {formatNumber(r.total)} requests ({r.iam} /iam, {r.whois} /whois, {r.whoami} /whoami)"
            onpointerenter={() => (hoverIdx = i)}
            onfocus={() => {
              hoverIdx = i;
              cursorIdx = i;
            }}
            onblur={() => (hoverIdx = null)}
            onclick={() => {
              if (swallowClick) return;
              if (r.total > 0 && onpick) {
                onpick(r.startMs, r.startMs + bucketWidthMs);
              }
            }}
            class="group/bar relative flex h-full min-w-0 flex-1 items-end rounded-xs outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <span
              aria-hidden="true"
              class="pointer-events-none absolute -inset-x-px inset-y-0 rounded-xs bg-foreground/[0.045] transition-opacity {hoverIdx === i && !dragSpan
                ? 'opacity-100'
                : 'opacity-0'}"
            ></span>

            {#if r.total === 0}
              <span class="h-[2px] w-full rounded-xs bg-muted/75"></span>
            {:else}
              <span
                class="hist-bar relative flex w-full flex-col-reverse gap-px overflow-hidden rounded-t-[2px]"
                style:height="{Math.max(3, (r.total / yPeak) * 100)}%"
                style:opacity={dimmed ? 0.42 : 1}
                style:--bar-idx={i}
              >
                {#each SERIES as s, j (s.id)}
                  {#if r.parts[j] > 0}
                    <span
                      class="w-full shrink-0"
                      style:height="{(r.parts[j] / r.total) * 100}%"
                      style:background={s.color}
                      style:opacity={activeKind && activeKind !== s.id ? 0.32 : 1}
                    ></span>
                  {/if}
                {/each}
              </span>
            {/if}
          </button>
        {/each}
      </div>

      <!-- Hover / Brush Tooltip -->
      {#if tooltip}
        <div
          aria-hidden="true"
          class="hist-tip pointer-events-none absolute top-0 left-0 z-20 w-52 rounded-lg border border-border bg-popover p-2.5 text-xs text-popover-foreground shadow-overlay"
          style:transform="translate3d({tooltip.x}px, 0, 0)"
        >
          <p class="mb-1.5 font-mono text-[11px] font-semibold text-foreground tabular-nums">
            {tooltip.label}
          </p>
          <div class="flex flex-col gap-1">
            {#each SERIES as s, j (s.id)}
              <div class="flex items-center gap-2 text-muted-foreground">
                <span class="size-2 shrink-0 rounded-xs" style:background={s.color}></span>
                <span class="font-mono">{s.label}</span>
                <span class="ms-auto font-medium text-foreground tabular-nums">
                  {formatNumber(tooltip.parts[j])}
                </span>
              </div>
            {/each}
          </div>
          <div class="mt-1.5 flex items-center border-t border-border pt-1.5 text-muted-foreground">
            <span>Total</span>
            <span class="ms-auto font-semibold text-foreground tabular-nums">
              {formatNumber(tooltip.total)}
            </span>
          </div>
        </div>
      {/if}

      <!-- X-Axis Time Ticks -->
      <div
        class="relative mt-2 h-4 text-[11px] text-faint-foreground tabular-nums"
        aria-hidden="true"
      >
        {#each xTicks as t (t.key)}
          <span class="absolute whitespace-nowrap" style:left="{t.at * 100}%">
            {t.label}
          </span>
        {/each}
      </div>
    </div>
  {/if}
</figure>

<style>
  .hist-bar {
    transform-origin: bottom;
  }

  @media (prefers-reduced-motion: no-preference) {
    .hist-bar {
      transition:
        height 260ms var(--ease-out),
        opacity 120ms ease-out;
      animation: hist-rise 420ms var(--ease-out) backwards;
      animation-delay: min(calc(var(--bar-idx) * 4ms), 180ms);
    }

    .hist-tip {
      transition: transform 120ms var(--ease-out);
    }
  }

  @keyframes hist-rise {
    from {
      transform: scaleY(0);
    }
  }
</style>
