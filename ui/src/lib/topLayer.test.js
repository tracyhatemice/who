import assert from "node:assert/strict";
import test from "node:test";
import {
  canTransitionDisplay,
  closeTopLayer,
  computeAnchoredRect,
  isOutsideElementRect,
  supportsTopLayerExit,
} from "./topLayer.js";

function createMockDialog({ open = true, animations = [] } = {}) {
  const attrs = new Map();
  let closeCalls = 0;
  return {
    get open() {
      return open;
    },
    set open(v) {
      open = Boolean(v);
    },
    get closeCalls() {
      return closeCalls;
    },
    setAttribute(name, val = "") {
      attrs.set(name, String(val));
    },
    hasAttribute(name) {
      return attrs.has(name);
    },
    removeAttribute(name) {
      attrs.delete(name);
    },
    getAnimations() {
      return animations;
    },
    close() {
      closeCalls += 1;
      open = false;
    },
  };
}

test("canTransitionDisplay and supportsTopLayerExit safely return false without DOM", () => {
  assert.equal(canTransitionDisplay(), false);
  assert.equal(supportsTopLayerExit(), false);
});

test("closeTopLayer sets data-closing, awaits animations, clears data-closing, and closes", async () => {
  let resolveAnim;
  const finished = new Promise((r) => {
    resolveAnim = r;
  });
  const dialog = createMockDialog({ open: true, animations: [{ finished }] });

  const closingPromise = closeTopLayer(dialog);
  assert.equal(dialog.hasAttribute("data-closing"), true);
  assert.equal(dialog.open, true);
  assert.equal(dialog.closeCalls, 0);

  // Concurrent close call reuses in-flight close without double-closing
  const secondPromise = closeTopLayer(dialog);
  assert.equal(secondPromise, closingPromise);

  resolveAnim();
  await closingPromise;

  assert.equal(dialog.hasAttribute("data-closing"), false);
  assert.equal(dialog.open, false);
  assert.equal(dialog.closeCalls, 1);
});

test("closeTopLayer aborts close if data-closing was removed by a reopen", async () => {
  let resolveAnim;
  const finished = new Promise((r) => {
    resolveAnim = r;
  });
  const dialog = createMockDialog({ open: true, animations: [{ finished }] });

  const closingPromise = closeTopLayer(dialog);
  assert.equal(dialog.hasAttribute("data-closing"), true);

  // Simulate reopening mid-exit
  dialog.removeAttribute("data-closing");
  resolveAnim();
  await closingPromise;

  assert.equal(dialog.open, true);
  assert.equal(dialog.closeCalls, 0);
});

test("closeTopLayer ignores child subtree spinners and infinite animations", async () => {
  const seenOpts = [];
  let resolveExit;
  const exitAnim = {
    effect: { getTiming: () => ({ iterations: 1 }) },
    finished: new Promise((r) => {
      resolveExit = r;
    }),
  };
  const infiniteSpinner = {
    effect: { getTiming: () => ({ iterations: Infinity }) },
    finished: new Promise(() => {}),
  };

  const dialog = {
    open: true,
    closeCalls: 0,
    attrs: new Map(),
    setAttribute(name, val = "") {
      this.attrs.set(name, String(val));
    },
    hasAttribute(name) {
      return this.attrs.has(name);
    },
    removeAttribute(name) {
      this.attrs.delete(name);
    },
    getAnimations(opts) {
      seenOpts.push(opts);
      if (opts?.subtree) {
        return [exitAnim, infiniteSpinner];
      }
      return [exitAnim, infiniteSpinner];
    },
    close() {
      this.closeCalls += 1;
      this.open = false;
    },
  };

  const startedAt = Date.now();
  const closing = closeTopLayer(dialog);
  resolveExit();
  await closing;
  const elapsedMs = Date.now() - startedAt;

  assert.equal(seenOpts.length, 1);
  assert.equal(Boolean(seenOpts[0]?.subtree), false);
  assert.ok(elapsedMs < 200, `expected fast exit without 450ms stall, got ${elapsedMs}ms`);
  assert.equal(dialog.open, false);
  assert.equal(dialog.closeCalls, 1);
});

test("closeTopLayer cleans activeCloses synchronously when there are no animations", async () => {
  const dialog = createMockDialog({ open: true, animations: [] });
  await closeTopLayer(dialog);
  assert.equal(dialog.open, false);
  assert.equal(dialog.closeCalls, 1);

  // Reopen with data-closing set; stale settled promise must not block subsequent close
  dialog.open = true;
  dialog.setAttribute("data-closing", "");
  await closeTopLayer(dialog);
  assert.equal(dialog.open, false);
  assert.equal(dialog.closeCalls, 2);
  assert.equal(dialog.hasAttribute("data-closing"), false);
});

test("closeTopLayer isolates tokens across reopen-then-reclose races", async () => {
  let rejectAnim1;
  let resolveAnim2;
  const anim1 = {
    finished: new Promise((_, rej) => {
      rejectAnim1 = rej;
    }),
  };
  const anim2 = {
    finished: new Promise((res) => {
      resolveAnim2 = res;
    }),
  };

  let callCount = 0;
  const dialog = createMockDialog({ open: true });
  dialog.getAnimations = () => {
    callCount += 1;
    return callCount === 1 ? [anim1] : [anim2];
  };

  const run1 = closeTopLayer(dialog);
  assert.equal(dialog.hasAttribute("data-closing"), true);

  // Cancel first close by reopening, then immediately start a second close before microtasks flush
  dialog.removeAttribute("data-closing");
  rejectAnim1(new Error("AbortError"));
  const run2 = closeTopLayer(dialog);

  await run1;
  assert.equal(dialog.open, true);
  assert.equal(dialog.closeCalls, 0);
  assert.equal(dialog.hasAttribute("data-closing"), true);

  resolveAnim2();
  await run2;
  assert.equal(dialog.open, false);
  assert.equal(dialog.closeCalls, 1);
  assert.equal(dialog.hasAttribute("data-closing"), false);
});

test("computeAnchoredRect places below trigger, flips above/left, and clamps inside viewport", () => {
  // Normal placement below and left-aligned
  assert.deepEqual(
    computeAnchoredRect(
      { left: 40, right: 140, top: 20, bottom: 52 },
      { width: 200, height: 150 },
      { width: 1024, height: 768 },
    ),
    { left: 40, top: 56 },
  );

  // Near right edge: aligns right edge and clamps within padding
  assert.deepEqual(
    computeAnchoredRect(
      { left: 950, right: 1010, top: 20, bottom: 52 },
      { width: 200, height: 150 },
      { width: 1024, height: 768 },
    ),
    { left: 810, top: 56 },
  );

  // Near bottom edge with room above: flips above trigger
  assert.deepEqual(
    computeAnchoredRect(
      { left: 40, right: 140, top: 680, bottom: 712 },
      { width: 200, height: 150 },
      { width: 1024, height: 768 },
    ),
    { left: 40, top: 526 },
  );

  // Oversized popover clamps safely inside viewport padding
  assert.deepEqual(
    computeAnchoredRect(
      { left: 2, right: 30, top: 2, bottom: 30 },
      { width: 500, height: 500 },
      { width: 375, height: 400 },
    ),
    { left: 8, top: 8 },
  );
});

test("isOutsideElementRect detects pointer coordinates outside element bounds", () => {
  const el = {
    getBoundingClientRect: () => ({ left: 100, right: 300, top: 50, bottom: 250 }),
  };
  assert.equal(isOutsideElementRect({ clientX: 150, clientY: 100 }, el), false);
  assert.equal(isOutsideElementRect({ clientX: 100, clientY: 50 }, el), false);
  assert.equal(isOutsideElementRect({ clientX: 99, clientY: 100 }, el), true);
  assert.equal(isOutsideElementRect({ clientX: 301, clientY: 100 }, el), true);
  assert.equal(isOutsideElementRect({ clientX: 150, clientY: 49 }, el), true);
  assert.equal(isOutsideElementRect({ clientX: 150, clientY: 251 }, el), true);
  assert.equal(isOutsideElementRect(null, el), false);
});
