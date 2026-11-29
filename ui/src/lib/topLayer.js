let supportsDisplayTransition;
const activeCloses = new WeakMap();

/**
 * Runtime probe detecting whether discrete `display` transitions actually keep
 * an element visible during exit (catches Firefox bug 1882408 where
 * CSS.supports('transition-behavior', 'allow-discrete') returns true as a no-op).
 *
 * @returns {boolean}
 */
export function canTransitionDisplay() {
  if (supportsDisplayTransition !== undefined) return supportsDisplayTransition;
  if (
    typeof window === "undefined" ||
    typeof document === "undefined" ||
    !window.CSS?.supports?.("transition-behavior", "allow-discrete") ||
    !document.body
  ) {
    return false;
  }

  const probe = document.createElement("div");
  // The shorthand is intentional: browsers that don't parse allow-discrete drop
  // the whole declaration, so display: none applies immediately.
  probe.style.cssText =
    "transition: display 1s allow-discrete !important; display: block;";
  document.body.appendChild(probe);
  getComputedStyle(probe).display;
  probe.style.display = "none";
  supportsDisplayTransition = getComputedStyle(probe).display === "block";
  probe.remove();
  return supportsDisplayTransition;
}

/**
 * Returns true when native top-layer exit transitions (`overlay` + discrete
 * `display`) are supported by the browser.
 *
 * @returns {boolean}
 */
export function supportsTopLayerExit() {
  if (typeof window === "undefined") return false;
  return Boolean(
    window.CSS?.supports?.("overlay", "auto") && canTransitionDisplay(),
  );
}

/**
 * Close a modal `<dialog>` smoothly across Chrome/Edge (native `overlay` +
 * `display` transitions) and Firefox/Safari (`data-closing` + `getAnimations`
 * fallback). Always cleans up `data-closing` and aborts cleanly if reopened.
 *
 * @param {HTMLDialogElement | null | undefined} dialogEl
 * @returns {Promise<void>}
 */
export function closeTopLayer(dialogEl) {
  if (!dialogEl) return Promise.resolve();
  if (!dialogEl.open) {
    dialogEl.removeAttribute?.("data-closing");
    activeCloses.delete(dialogEl);
    return Promise.resolve();
  }

  if (supportsTopLayerExit()) {
    dialogEl.removeAttribute?.("data-closing");
    activeCloses.delete(dialogEl);
    dialogEl.close();
    return Promise.resolve();
  }

  const existing = activeCloses.get(dialogEl);
  if (existing && dialogEl.hasAttribute?.("data-closing")) {
    return existing.promise;
  }

  const token = { promise: null };
  activeCloses.set(dialogEl, token);
  dialogEl.setAttribute("data-closing", "");

  const animations = (dialogEl.getAnimations?.() ?? []).filter(
    (anim) => anim && anim.effect?.getTiming?.().iterations !== Infinity,
  );

  if (animations.length === 0) {
    if (activeCloses.get(dialogEl) === token) {
      activeCloses.delete(dialogEl);
    }
    if (dialogEl.hasAttribute("data-closing")) {
      if (dialogEl.open) {
        dialogEl.close();
      }
      dialogEl.removeAttribute("data-closing");
    }
    return Promise.resolve();
  }

  let timer;
  const promise = (async () => {
    let isCurrent = false;
    try {
      await Promise.race([
        Promise.allSettled(animations.map((anim) => anim.finished)),
        new Promise((resolve) => {
          timer = setTimeout(resolve, 450);
        }),
      ]);
    } finally {
      clearTimeout(timer);
      isCurrent = activeCloses.get(dialogEl) === token;
      if (isCurrent) {
        activeCloses.delete(dialogEl);
      }
    }

    if (!isCurrent || !dialogEl.hasAttribute("data-closing")) return;
    if (dialogEl.open) {
      dialogEl.close();
    }
    dialogEl.removeAttribute("data-closing");
  })();

  token.promise = promise;
  return promise;
}

/**
 * Returns true when native CSS Anchor Positioning (`position-area` and `anchor-name`) is supported.
 *
 * @returns {boolean}
 */
export function supportsAnchorPositioning() {
  if (typeof window === "undefined") return false;
  return Boolean(
    window.CSS?.supports?.("position-area", "block-end") &&
      window.CSS?.supports?.("anchor-name", "--a"),
  );
}

/**
 * Compute viewport-clamped `position: fixed` coordinates for a popover relative
 * to its trigger rect when CSS Anchor Positioning is unavailable.
 *
 * @param {{ left: number, right: number, top: number, bottom: number }} triggerRect
 * @param {{ width: number, height: number }} popoverRect
 * @param {{ width: number, height: number }} viewport
 * @param {{ gap?: number, padding?: number }} [opts]
 * @returns {{ left: number, top: number }}
 */
export function computeAnchoredRect(
  triggerRect,
  popoverRect,
  viewport,
  { gap = 4, padding = 8 } = {},
) {
  const maxLeft = Math.max(padding, viewport.width - popoverRect.width - padding);
  const maxTop = Math.max(padding, viewport.height - popoverRect.height - padding);

  let left = triggerRect.left;
  if (left + popoverRect.width > viewport.width - padding) {
    left = triggerRect.right - popoverRect.width;
  }
  left = Math.min(Math.max(padding, left), maxLeft);

  const belowTop = triggerRect.bottom + gap;
  const aboveTop = triggerRect.top - popoverRect.height - gap;
  let top = belowTop;
  if (belowTop + popoverRect.height > viewport.height - padding) {
    if (
      aboveTop >= padding ||
      triggerRect.top - padding > viewport.height - triggerRect.bottom - padding
    ) {
      top = aboveTop;
    }
  }
  top = Math.min(Math.max(padding, top), maxTop);

  return { left: Math.round(left), top: Math.round(top) };
}

/**
 * Apply viewport-clamped `position: fixed` coordinates on popovers in browsers
 * lacking `position-area` support.
 *
 * @param {HTMLElement | null | undefined} triggerEl
 * @param {HTMLElement | null | undefined} popoverEl
 * @param {{ gap?: number, padding?: number }} [opts]
 */
export function positionAnchoredPopover(triggerEl, popoverEl, opts) {
  if (
    !triggerEl ||
    !popoverEl ||
    typeof window === "undefined" ||
    supportsAnchorPositioning()
  ) {
    return;
  }
  const rect = computeAnchoredRect(
    triggerEl.getBoundingClientRect(),
    popoverEl.getBoundingClientRect(),
    { width: window.innerWidth, height: window.innerHeight },
    opts,
  );
  popoverEl.style.left = `${rect.left}px`;
  popoverEl.style.top = `${rect.top}px`;
}

/**
 * Clear inline fallback coordinates applied by `positionAnchoredPopover`.
 *
 * @param {HTMLElement | null | undefined} popoverEl
 */
export function clearAnchoredPosition(popoverEl) {
  if (!popoverEl) return;
  popoverEl.style.removeProperty("left");
  popoverEl.style.removeProperty("top");
}

/**
 * Subscribe to viewport resize/scroll while a fallback-positioned popover is open.
 *
 * @param {HTMLElement | null | undefined} triggerEl
 * @param {HTMLElement | null | undefined} popoverEl
 * @param {{ gap?: number, padding?: number }} [opts]
 * @returns {() => void}
 */
export function bindAnchoredPosition(triggerEl, popoverEl, opts) {
  if (
    !triggerEl ||
    !popoverEl ||
    typeof window === "undefined" ||
    supportsAnchorPositioning()
  ) {
    return () => {};
  }
  const update = () => positionAnchoredPopover(triggerEl, popoverEl, opts);
  update();
  window.addEventListener("resize", update);
  window.addEventListener("scroll", update, true);
  return () => {
    window.removeEventListener("resize", update);
    window.removeEventListener("scroll", update, true);
  };
}

/**
 * Return true when pointer event coordinates fall outside `element`'s bounding rect.
 *
 * @param {{ clientX: number, clientY: number } | null | undefined} event
 * @param {{ getBoundingClientRect: () => DOMRect } | null | undefined} element
 * @returns {boolean}
 */
export function isOutsideElementRect(event, element) {
  if (!event || !element) return false;
  const r = element.getBoundingClientRect();
  return (
    event.clientX < r.left ||
    event.clientX > r.right ||
    event.clientY < r.top ||
    event.clientY > r.bottom
  );
}
