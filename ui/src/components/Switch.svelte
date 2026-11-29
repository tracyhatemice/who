<script>
let {
  checked = $bindable(false),
  id = undefined,
  disabled = false,
  label = undefined,
  onchange = undefined,
  class: className = "",
} = $props();

function toggle(e) {
  e.stopPropagation();
  if (disabled) return;
  checked = !checked;
  onchange?.(checked);
}
</script>

<button
  {id}
  type="button"
  role="switch"
  aria-checked={checked}
  aria-label={label}
  {disabled}
  data-on={checked ? "true" : "false"}
  onclick={toggle}
  class="t-toggle group/switch relative inline-flex h-[18.4px] w-[32.66px] shrink-0 items-center rounded-full border border-transparent outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:cursor-not-allowed disabled:opacity-50 data-[on=false]:bg-input data-[on=true]:bg-primary {className}"
>
  <span
    aria-hidden="true"
    class="t-toggle-thumb pointer-events-none ms-px block h-3.5 rounded-full bg-background dark:group-data-[on=true]/switch:bg-primary-foreground"
  ></span>
</button>
