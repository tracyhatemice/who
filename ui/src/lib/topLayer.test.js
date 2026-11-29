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
