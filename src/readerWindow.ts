// Fetch a screenful directly around the hit, even beyond the bridge's per-call limit.
export function initialWindow(focusSeq: number | null) {
  return { from: Math.max(0, (focusSeq ?? 0) - 8), limit: 24 };
}

// Positions are sorted. Read only a few bounding boxes per scroll event,
// even after the reader has paged through thousands of messages.
export function lastAtOrBefore<T>(items: ArrayLike<T>, target: number, position: (item: T) => number) {
  let low = 0;
  let high = items.length;
  while (low < high) {
    const mid = Math.floor((low + high) / 2);
    if (position(items[mid]!) <= target) low = mid + 1;
    else high = mid;
  }
  return low - 1;
}
