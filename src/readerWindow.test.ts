import { expect, test } from "bun:test";
import { initialWindow, lastAtOrBefore } from "./readerWindow";

test("a deep hit and its neighbors fit in a single bounded request", () => {
  for (const seq of [0, 1, 1900, 2000, 50000]) {
    const {from, limit} = initialWindow(seq);
    expect(from).toBeGreaterThanOrEqual(0);
    expect(from).toBeLessThanOrEqual(Math.max(0, seq - 1));
    expect(from + limit).toBeGreaterThan(seq + 1);
    expect(limit).toBeLessThanOrEqual(64);
  }
  expect(initialWindow(null).from).toBe(0);
});

test("the outline follows the previous prompt when a page begins mid-reply", () => {
  const prompts = [4, 22, 230, 905];
  const loaded = [{ seq: 230, top: 125 }, { seq: 905, top: 460 }];
  const current = (edge: number) => {
    const i = lastAtOrBefore(loaded, edge, (m) => m.top);
    return lastAtOrBefore(prompts, loaded[i]?.seq ?? 221, (seq) => seq);
  };
  expect(current(0)).toBe(1);
  expect(current(125)).toBe(2);
  expect(current(459)).toBe(2);
  expect(current(460)).toBe(3);
  expect(lastAtOrBefore([], 0, () => 0)).toBe(-1);
});
