/**
 * Build a compact Cap-style pagination sequence with ellipsis ("…"),
 * always showing first, last, and current ± 1 when totalPages > 7.
 *
 * @param {number} page
 * @param {number} totalPages
 * @returns {(number | "…")[]}
 */
export function buildPageNumbers(page, totalPages) {
  const total = Math.trunc(Number(totalPages) || 0);
  if (total <= 0) return [];
  if (total <= 7) {
    return Array.from({ length: total }, (_, idx) => idx + 1);
  }

  const current = Math.min(Math.max(1, Math.trunc(Number(page) || 1)), total);
  const points = new Set([1, total]);
  for (let p = current - 1; p <= current + 1; p++) {
    if (p >= 1 && p <= total) points.add(p);
  }

  const sorted = [...points].sort((a, b) => a - b);
  const result = [];
  for (let i = 0; i < sorted.length; i++) {
    const val = sorted[i];
    if (i > 0) {
      const prev = sorted[i - 1];
      if (val - prev === 2) {
        result.push(prev + 1);
      } else if (val - prev > 2) {
        result.push("…");
      }
    }
    result.push(val);
  }
  return result;
}

/**
 * Slice an array for client-side pagination with automatic page clamping.
 *
 * @template T
 * @param {T[]} items
 * @param {number} [page=1]
 * @param {number} [pageSize=25]
 * @returns {{ items: T[], total: number, page: number, pageSize: number, totalPages: number, start: number, end: number }}
 */
export function paginateSlice(items, page = 1, pageSize = 25) {
  const list = Array.isArray(items) ? items : [];
  const total = list.length;
  const size = Math.max(1, Math.trunc(Number(pageSize) || 25));
  if (total === 0) {
    return {
      items: [],
      total: 0,
      page: 1,
      pageSize: size,
      totalPages: 0,
      start: 0,
      end: 0,
    };
  }

  const totalPages = Math.ceil(total / size);
  const safePage = Math.min(
    Math.max(1, Math.trunc(Number(page) || 1)),
    totalPages,
  );
  const offset = (safePage - 1) * size;
  const sliced = list.slice(offset, offset + size);

  return {
    items: sliced,
    total,
    page: safePage,
    pageSize: size,
    totalPages,
    start: offset + 1,
    end: offset + sliced.length,
  };
}
