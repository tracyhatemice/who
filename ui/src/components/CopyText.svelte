<script>
import { copyToClipboard } from "../lib/clipboard.js";
import { toast } from "../lib/toast.svelte.js";
import Icon from "./Icon.svelte";

let {
  value = "",
  label = "Copy to clipboard",
  inline = false,
  iconOnly = false,
  wrap = false,
  secret = false,
  class: className = "",
} = $props();

let copied = $state(false);
let timer = null;

async function copy(e) {
  e.stopPropagation();
  if (!value) return;
  try {
    const ok = await copyToClipboard(value);
    if (!ok) return;
    copied = true;
    clearTimeout(timer);
    timer = setTimeout(() => {
      copied = false;
    }, 1600);
  } catch {
    toast.error("Failed to copy to clipboard");
  }
}
</script>

{#if iconOnly}
  <button
    type="button"
    onclick={copy}
    title={copied ? "Copied!" : label}
    aria-label={copied ? "Copied" : `${label}: ${value}`}
    class="grid size-6 shrink-0 place-items-center rounded-md text-faint-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60 {className}"
  >
    <Icon
      name={copied ? "check" : "copy"}
      size={12.5}
      class={copied ? "text-success" : ""}
    />
  </button>
{:else if inline}
  <button
    type="button"
    onclick={copy}
    title={copied ? "Copied!" : `${label}: ${value}`}
    aria-label={copied ? "Copied" : `${label} ${value}`}
    class="group/copy inline-flex max-w-full min-w-0 items-center gap-1.5 rounded-md px-1.5 py-0.5 font-mono text-xs tabular-nums text-foreground transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/60 {className}"
  >
    <span class="truncate">{value}</span>
    <span
      class="shrink-0 text-faint-foreground transition-opacity group-hover/copy:text-foreground {copied ? 'text-success opacity-100' : 'opacity-65 group-hover/copy:opacity-100'}"
    >
      <Icon name={copied ? "check" : "copy"} size={12.5} />
    </span>
  </button>
{:else}
  <div
    class="flex {wrap ? 'min-h-9 items-start py-1.5' : 'h-9 items-center'} w-full min-w-0 gap-2 rounded-[10px] border border-border bg-muted/65 pr-1 pl-3 {className}"
  >
    <code
      class="min-w-0 flex-1 {wrap ? 'py-0.5 leading-relaxed break-all whitespace-pre-wrap' : 'truncate'} font-mono text-xs tabular-nums text-foreground {secret
        ? 'blur-[3px] transition-[filter] duration-150 hover:blur-none focus-within:blur-none'
        : ''}"
    >
      {value}
    </code>
    <button
      type="button"
      onclick={copy}
      aria-label={copied ? "Copied" : label}
      title={copied ? "Copied!" : label}
      class="grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-background hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
    >
      <Icon
        name={copied ? "check" : "copy"}
        size={14}
        class={copied ? "text-success" : ""}
      />
    </button>
  </div>
{/if}
