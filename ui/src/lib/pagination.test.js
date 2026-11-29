import assert from "node:assert/strict";
import test from "node:test";
import { buildPageNumbers, paginateSlice } from "./pagination.js";

test("buildPageNumbers handles 0 and small page counts 1..7 without ellipsis", () => {
  assert.deepEqual(buildPageNumbers(1, 0), []);
  assert.deepEqual(buildPageNumbers(1, -3), []);
  assert.deepEqual(buildPageNumbers(1, 1), [1]);
  assert.deepEqual(buildPageNumbers(2, 5), [1, 2, 3, 4, 5]);
  assert.deepEqual(buildPageNumbers(4, 7), [1, 2, 3, 4, 5, 6, 7]);
});

test("buildPageNumbers inserts ellipsis near start, middle, and end", () => {
  // Near start
  assert.deepEqual(buildPageNumbers(1, 12), [1, 2, "…", 12]);
  assert.deepEqual(buildPageNumbers(2, 12), [1, 2, 3, "…", 12]);
  assert.deepEqual(buildPageNumbers(4, 12), [1, 2, 3, 4, 5, "…", 12]);

  // Middle (matches Cap spec example)
  assert.deepEqual(buildPageNumbers(5, 12), [1, "…", 4, 5, 6, "…", 12]);
  assert.deepEqual(buildPageNumbers(6, 12), [1, "…", 5, 6, 7, "…", 12]);

  // Near end
  assert.deepEqual(buildPageNumbers(9, 12), [1, "…", 8, 9, 10, 11, 12]);
  assert.deepEqual(buildPageNumbers(11, 12), [1, "…", 10, 11, 12]);
  assert.deepEqual(buildPageNumbers(12, 12), [1, "…", 11, 12]);

  // Out-of-bounds page clamps within 1..totalPages
  assert.deepEqual(buildPageNumbers(0, 12), [1, 2, "…", 12]);
  assert.deepEqual(buildPageNumbers(99, 12), [1, "…", 11, 12]);
});

test("paginateSlice slices page 1, middle page, clamps out-of-bounds page, and handles empty array", () => {
  const items = Array.from({ length: 63 }, (_, i) => `item-${i + 1}`);

  const p1 = paginateSlice(items, 1, 25);
  assert.equal(p1.total, 63);
  assert.equal(p1.page, 1);
  assert.equal(p1.pageSize, 25);
  assert.equal(p1.totalPages, 3);
  assert.equal(p1.start, 1);
  assert.equal(p1.end, 25);
  assert.equal(p1.items.length, 25);
  assert.equal(p1.items[0], "item-1");
  assert.equal(p1.items[24], "item-25");

  const p2 = paginateSlice(items, 2, 25);
  assert.equal(p2.page, 2);
  assert.equal(p2.start, 26);
  assert.equal(p2.end, 50);
  assert.equal(p2.items[0], "item-26");
  assert.equal(p2.items[24], "item-50");

  const clampedHigh = paginateSlice(items, 99, 25);
  assert.equal(clampedHigh.page, 3);
  assert.equal(clampedHigh.start, 51);
  assert.equal(clampedHigh.end, 63);
  assert.equal(clampedHigh.items.length, 13);
  assert.equal(clampedHigh.items[0], "item-51");
  assert.equal(clampedHigh.items[12], "item-63");

  const clampedLow = paginateSlice(items, -4, 25);
  assert.equal(clampedLow.page, 1);
  assert.equal(clampedLow.start, 1);
  assert.equal(clampedLow.end, 25);

  const empty = paginateSlice([], 1, 25);
  assert.deepEqual(empty, {
    items: [],
    total: 0,
    page: 1,
    pageSize: 25,
    totalPages: 0,
    start: 0,
    end: 0,
  });
});
